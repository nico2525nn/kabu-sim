# Run with: pip install -r requirements-dev.txt && pytest test_collector.py
import math
import os
import subprocess
import sys
import time
from datetime import datetime, timezone

import pandas as pd
import pytest
from fastapi.testclient import TestClient

os.environ["COLLECTOR_TOKEN"] = "test-only-token"
import app as collector  # noqa: E402


client = TestClient(collector.app)
H = {"X-Internal-Token": collector.TOKEN}


@pytest.mark.parametrize("token", [None, "", "dev-internal-token", "change-me-internal-token"])
def test_collector_does_not_start_without_its_own_secret(token):
    env = {k: v for k, v in os.environ.items() if k != "COLLECTOR_TOKEN"}
    if token is not None:
        env["COLLECTOR_TOKEN"] = token
    done = subprocess.run([sys.executable, "-c", "import app"], env=env, capture_output=True, text=True,
                          cwd=os.path.dirname(os.path.abspath(__file__)))
    assert done.returncode != 0
    assert "COLLECTOR_TOKEN must be set" in done.stderr


def test_health_and_auth():
    r = client.get("/internal/health")
    assert r.status_code == 200
    assert r.json()["ok"] is True
    # Capabilities must not claim a proven websocket stream.
    assert r.json()["capability"]["quoteStream"] is False
    assert r.json()["capability"]["streamAvailable"] is True
    assert r.json()["capability"]["streamDeliveries"] == 0
    assert client.get("/internal/quotes?symbols=AAPL").status_code == 401


def test_quote_rejects_bad_provider_values_and_does_not_fake(monkeypatch):
    monkeypatch.setattr(collector.yf, "Ticker", lambda symbol: (_ for _ in ()).throw(RuntimeError("provider down")))
    # Clear cache keys that could hide the failure.
    collector.cache._data.clear()
    r = client.get("/internal/quotes?symbols=NOPE", headers=H)
    assert r.status_code == 200
    body = r.json()
    assert body["quotes"] == []
    assert body["errors"][0]["code"] == "QUOTE_UNAVAILABLE"


def test_quote_from_info_price_basis_and_time():
    q = collector._quote_from_info("7203.T", {
        "regularMarketPrice": 3384.0,
        "regularMarketTime": 1795761000,
        "previousClose": 3377.0,
        "currency": "JPY",
        "exchange": "JPX",
        "marketState": "CLOSED",
        "longName": "Toyota",
        "quoteType": "EQUITY",
    }, "now")
    assert q["price"] == "3384"
    assert q["priceBasis"] == "TRADED"
    assert q["market"] == "JP"
    assert q["marketTime"].startswith("2026-")


def test_search_filters_to_jp_us_common_equities(monkeypatch):
    class Result:
        quotes = [
            {"symbol": "AAPL", "quoteType": "EQUITY", "exchange": "NMS", "longname": "Apple"},
            {"symbol": "AAPL.TO", "quoteType": "EQUITY", "exchange": "TOR", "longname": "Apple Toronto"},
            {"symbol": "SPY", "quoteType": "ETF", "exchange": "PCX", "longname": "SPDR S&P 500"},
            {"symbol": "AAPL240119C", "quoteType": "OPTION", "exchange": "OPR"},
        ]
    monkeypatch.setattr(collector.yf, "Search", lambda *a, **k: Result())
    collector.cache._data.clear()
    r = client.get("/internal/search?q=apple&market=US", headers=H)
    assert r.status_code == 200
    assert [x["symbol"] for x in r.json()["results"]] == ["AAPL"]


def test_market_metadata_wins_over_suffix_and_unknown_is_not_us():
    assert collector._market("AAPL", "NMS") == "US"
    assert collector._market("7203.T", "JPX") == "JP"
    assert collector._market("AAPL.TO", "TOR") == ""
    assert collector._market("AAPL", None) == ""
    assert collector._market("USDJPY=X", "CCY") == "FX"


class FakeTicker:
    def __init__(self, symbol):
        self.symbol = symbol

    def history(self, **kwargs):
        idx = pd.DatetimeIndex([pd.Timestamp("2026-11-27 00:00:00", tz="Asia/Tokyo")])
        return pd.DataFrame({
            "Open": [100.0], "High": [110.0], "Low": [90.0], "Close": [105.0],
            "Adj Close": [52.5], "Volume": [1000], "Dividends": [0.0], "Stock Splits": [0.0],
        }, index=idx)

    def get_history_metadata(self):
        return {"currency": "JPY"}

    @property
    def calendar(self):
        return {"Earnings Date": ["2026-12-10"], "Ex-Dividend Date": "2026-12-01"}

    @property
    def dividends(self):
        return pd.Series([10.0], index=pd.DatetimeIndex([pd.Timestamp("2026-06-01", tz="Asia/Tokyo")]))


def test_incomplete_info_takes_price_and_listing_from_the_fallback(monkeypatch):
    class FastInfo:
        last_price, previous_close, currency, exchange = 201.0, 200.0, "USD", "NMS"

    class Incomplete(FakeTicker):
        info = {"longName": "Apple"}
        fast_info = FastInfo()

    class NoExchange(Incomplete):
        info = {"regularMarketPrice": 202.0, "regularMarketTime": 1795761000, "currency": "USD"}

    for ticker in (Incomplete, NoExchange):
        monkeypatch.setattr(collector.yf, "Ticker", ticker)
        collector.cache._data.clear()
        body = client.get("/internal/quotes?symbols=AAPL", headers=H).json()
        quote = body["quotes"][0]
        assert (quote["market"], quote["exchange"], quote["currency"]) == ("US", "NMS", "USD")
        assert quote["marketTime"] and quote["price"] != "0"


def test_currency_is_never_guessed():
    assert collector._currency("005930.KS", {"currency": "KRW"}) == "KRW"
    assert collector._currency("7203.T", {}) == "JPY"
    assert collector._currency("USDJPY=X", None) == "JPY"
    for unknown in ("AAPL", "005930.KS", "EURUSD=X"):
        assert collector._currency(unknown, {}) == ""
    assert collector._quote_from_info("AAPL", {"regularMarketPrice": 1.0}, "now")["currency"] == ""


def test_bars_and_actions_take_the_currency_from_the_chart(monkeypatch):
    class Seoul(FakeTicker):
        splits = None

        def get_history_metadata(self):
            return {"currency": "KRW"}

    class Unknown(Seoul):
        def get_history_metadata(self):
            raise RuntimeError("no metadata")

    for ticker, want in ((Seoul, "KRW"), (Unknown, "")):
        monkeypatch.setattr(collector.yf, "Ticker", ticker)
        collector.cache._data.clear()
        assert client.get("/internal/bars?symbol=005930.KS&range=5d&interval=1d", headers=H).json()["currency"] == want
        actions = client.get("/internal/corporate-actions?symbol=005930.KS", headers=H).json()["actions"]
        assert [a["currency"] for a in actions] == [want] * 2
        expires, _ = collector.cache._data["corpactions:005930.KS"]
        # An unknown currency is asked again soon.
        assert (expires - time.monotonic() <= collector.PARTIAL_TTL) == (want == "")


def test_bars_split_and_total_return_labels(monkeypatch):
    monkeypatch.setattr(collector.yf, "Ticker", FakeTicker)
    collector.cache._data.clear()
    r = client.get("/internal/bars?symbol=7203.T&range=5d&interval=1d&adjusted=false", headers=H)
    assert r.status_code == 200
    body = r.json()
    assert body["priceBasis"] == "SPLIT_ADJUSTED"
    assert body["bars"][0]["c"] == "105"
    collector.cache._data.clear()
    r = client.get("/internal/bars?symbol=7203.T&range=5d&interval=1d&adjusted=true", headers=H)
    body = r.json()
    assert body["priceBasis"] == "TOTAL_RETURN_ADJUSTED"
    assert body["bars"][0]["c"] == "52.5"


def test_events_never_claim_cash(monkeypatch):
    monkeypatch.setattr(collector.yf, "Ticker", FakeTicker)
    collector.cache._data.clear()
    r = client.get("/internal/events?symbol=7203.T", headers=H)
    assert r.status_code == 200
    body = r.json()
    assert "schedules never create cash" in body["note"]
    assert body["earnings"][0]["type"] == "EARNINGS"


def test_rankings_shape_and_error_are_explicit(monkeypatch):
    captured = {}

    def fake_screen(query, size=None, sortField=None, sortAsc=None):
        captured["sort"] = sortField
        return {"total": 3, "quotes": [
            {
                "symbol": "7203.T", "quoteType": "EQUITY", "exchange": "JPX", "currency": "JPY",
                "longName": "Toyota", "regularMarketPrice": 3384.0, "regularMarketChangePercent": 1.2,
                "regularMarketVolume": 100, "marketCap": 1, "regularMarketTime": 1795761000,
            },
            {
                "symbol": "AAPL.TO", "quoteType": "EQUITY", "exchange": "TOR", "currency": "CAD",
                "longName": "Apple Toronto", "regularMarketPrice": 1.0, "regularMarketChangePercent": 1.0,
                "regularMarketVolume": 100, "marketCap": 1, "regularMarketTime": 1795761000,
            },
            {
                "symbol": "1306.T", "quoteType": "ETF", "exchange": "JPX", "currency": "JPY",
                "longName": "ETF", "regularMarketPrice": 1.0, "regularMarketChangePercent": 1.0,
                "regularMarketVolume": 100, "marketCap": 1, "regularMarketTime": 1795761000,
            },
        ]}
    monkeypatch.setattr(collector.yf, "screen", fake_screen)
    collector.cache._data.clear()
    r = client.get("/internal/rankings?market=JP&preset=gainers&limit=5", headers=H)
    assert r.status_code == 200
    body = r.json()
    assert [x["symbol"] for x in body["items"]] == ["7203.T"]
    assert body["items"][0]["market"] == "JP"
    assert body["universe"] != "only viewed instruments"
    assert captured["sort"] == "percentchange"


def _run(coro):
    import asyncio
    return asyncio.run(coro)


class _StreamSocket:
    instances = []
    mode = "quote"

    def __init__(self, **kwargs):
        self.listen_called = False
        self.closed = False
        self.__class__.instances.append(self)

    async def subscribe(self, symbols):
        self.symbols = symbols

    async def listen(self, message_handler=None):
        self.listen_called = True
        if self.mode == "quote":
            await message_handler({"id": "AAPL", "price": 100, "time": 1795950000000})
            import asyncio
            await asyncio.sleep(5)
        elif self.mode == "error":
            raise RuntimeError("socket failed")
        elif self.mode == "reconnect":
            if len(self.__class__.instances) == 1:
                raise RuntimeError("first disconnect")
            await message_handler({"id": "AAPL", "price": 101, "time": 1795950000000})
            import asyncio
            await asyncio.sleep(5)

    async def close(self):
        self.closed = True


def test_stream_requires_listen_to_receive(monkeypatch):
    import asyncio
    _StreamSocket.mode = "quote"
    _StreamSocket.instances = []
    monkeypatch.setattr(collector, "AsyncWebSocket", _StreamSocket)

    async def go():
        response = await collector.stream(symbols="AAPL", x_internal_token=collector.TOKEN)
        gen = response.body_iterator
        first = await asyncio.wait_for(anext(gen), 1)
        assert first.startswith(b'{"type": "subscribed"')
        second = await asyncio.wait_for(anext(gen), 1)
        assert b'"type": "quote"' in second
        assert _StreamSocket.instances[-1].listen_called is True
        await gen.aclose()
    _run(go())


def test_stream_listen_exception_is_explicit(monkeypatch):
    import asyncio
    _StreamSocket.mode = "error"
    _StreamSocket.instances = []
    monkeypatch.setattr(collector, "AsyncWebSocket", _StreamSocket)

    async def go():
        response = await collector.stream(symbols="AAPL", x_internal_token=collector.TOKEN)
        gen = response.body_iterator
        await asyncio.wait_for(anext(gen), 1)
        frame = await asyncio.wait_for(anext(gen), 1)
        assert b"STREAM_FAILED" in frame
        await gen.aclose()
    _run(go())


def test_stream_disconnect_closes_socket(monkeypatch):
    import asyncio
    _StreamSocket.mode = "quote"
    _StreamSocket.instances = []
    monkeypatch.setattr(collector, "AsyncWebSocket", _StreamSocket)

    async def go():
        response = await collector.stream(symbols="AAPL", x_internal_token=collector.TOKEN)
        gen = response.body_iterator
        await asyncio.wait_for(anext(gen), 1)
        await gen.aclose()
        await asyncio.sleep(0.05)
        assert _StreamSocket.instances[-1].closed is True
    _run(go())


def test_stream_reconnects_after_listen_failure(monkeypatch):
    import asyncio
    _StreamSocket.mode = "reconnect"
    _StreamSocket.instances = []
    monkeypatch.setattr(collector, "AsyncWebSocket", _StreamSocket)

    async def go():
        response = await collector.stream(symbols="AAPL", x_internal_token=collector.TOKEN)
        gen = response.body_iterator
        await asyncio.wait_for(anext(gen), 1)
        # reconnect delay is 1s; consume until the quote frame.
        deadline = asyncio.get_running_loop().time() + 3
        saw_quote = False
        while asyncio.get_running_loop().time() < deadline:
            frame = await asyncio.wait_for(anext(gen), 3)
            if b'"type": "quote"' in frame:
                saw_quote = True
                break
        assert saw_quote
        assert len(_StreamSocket.instances) >= 2
        await gen.aclose()
    _run(go())


def test_partial_events_are_reported_and_not_cached_for_hours(monkeypatch):
    class Ticker:
        @property
        def calendar(self):
            raise RuntimeError("calendar down")

        dividends = pd.Series([1.5], index=[pd.Timestamp("2026-09-29", tz="Asia/Tokyo")])

    monkeypatch.setattr(collector.yf, "Ticker", lambda symbol: Ticker())
    collector.cache._data.clear()
    body = client.get("/internal/events?symbol=7203.T", headers=H).json()
    assert body["errors"][0]["code"] == "CALENDAR_FAILED"
    assert len(body["dividends"]) == 1
    expires, _ = collector.cache._data["events:7203.T"]
    assert expires - time.monotonic() <= collector.PARTIAL_TTL
