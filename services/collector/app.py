"""
kabu-sim market collector.

The only responsibility of this process is fetching Yahoo Finance data through
yfinance, recording provider metadata, and returning a stable internal JSON
contract. It never writes accounts, orders, balances or the Go database.

The service is designed to be reachable only on an internal network. All
endpoints except /internal/health require X-Internal-Token.

Price semantics:
- Live quotes are raw traded/last values, priceBasis=TRADED.
- History is fetched with auto_adjust=False, actions=True. Yahoo OHLC is still
  split-adjusted; we label that SPLIT_ADJUSTED. adjusted=true additionally
  scales OHLC by Adj Close / Close and labels TOTAL_RETURN_ADJUSTED.
- No missing quote is replaced with fake data. Fixtures are used only by tests.
"""
from __future__ import annotations

import asyncio
import json
import logging
import math
import os
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from typing import Any, AsyncIterator, Literal

import yfinance as yf
from fastapi import FastAPI, Header, HTTPException, Query, Request
from fastapi.responses import StreamingResponse

try:
    from yfinance import AsyncWebSocket
except Exception:  # pragma: no cover - version guard
    AsyncWebSocket = None  # type: ignore

log = logging.getLogger("uvicorn.error")

COLLECTOR_VERSION = "1.0.0"
PROVIDER = "yahoo/yfinance"
YF_VERSION = getattr(yf, "__version__", "unknown")
TOKEN = os.environ.get("COLLECTOR_TOKEN", "").strip()
if TOKEN in ("", "dev-internal-token", "change-me-internal-token"):
    # The two names are published examples, so they protect nothing.
    raise RuntimeError("COLLECTOR_TOKEN must be set to a secret of your own (openssl rand -hex 32)")
MAX_WORKERS = max(1, int(os.environ.get("COLLECTOR_CONCURRENCY", "4")))
RATE_PER_SECOND = max(1.0, float(os.environ.get("COLLECTOR_RATE_PER_SECOND", "8")))
QUOTE_TTL = max(1.0, float(os.environ.get("COLLECTOR_QUOTE_TTL", "3")))
STREAM_LAST_DELIVERY_AT: str | None = None
STREAM_LAST_SYMBOL = ""
STREAM_DELIVERIES = 0
PARTIAL_TTL = 300
CACHE_MAX = max(100, int(os.environ.get("COLLECTOR_CACHE_MAX", "4000")))

app = FastAPI(title="kabu-sim collector", version=COLLECTOR_VERSION, docs_url=None, redoc_url=None)
executor = ThreadPoolExecutor(max_workers=MAX_WORKERS, thread_name_prefix="yfinance")
sem = threading.BoundedSemaphore(MAX_WORKERS)
rate_lock = threading.Lock()
next_token_at = 0.0


def _now() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="seconds").replace("+00:00", "Z")


def _iso_epoch(epoch: Any) -> str | None:
    try:
        ts = float(epoch)
        if not math.isfinite(ts) or ts <= 0:
            return None
        return datetime.fromtimestamp(ts, tz=timezone.utc).isoformat(timespec="seconds").replace("+00:00", "Z")
    except Exception:
        return None


def _iso_index(value: Any) -> str | None:
    try:
        if hasattr(value, "to_pydatetime"):
            value = value.to_pydatetime()
        if isinstance(value, datetime):
            if value.tzinfo is None:
                value = value.replace(tzinfo=timezone.utc)
            return value.isoformat(timespec="seconds")
        return str(value)
    except Exception:
        return None


def _num(value: Any) -> str | None:
    try:
        if value is None:
            return None
        f = float(value)
        if not math.isfinite(f):
            return None
        # Preserve provider precision; avoid scientific notation for normal
        # market values while still allowing large integers.
        return format(f, ".10g")
    except Exception:
        return None


def _intstr(value: Any) -> str:
    n = _num(value)
    if n is None:
        return "0"
    try:
        return str(int(float(n)))
    except Exception:
        return "0"


def _safe(value: Any) -> Any:
    if value is None:
        return None
    if isinstance(value, (str, bool, int)):
        return value
    if isinstance(value, float):
        return value if math.isfinite(value) else None
    if isinstance(value, dict):
        return {str(k): _safe(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [_safe(v) for v in value]
    try:
        if hasattr(value, "isoformat"):
            return value.isoformat()
    except Exception:
        pass
    return str(value)


class TTLCache:
    def __init__(self, max_items: int = CACHE_MAX):
        self._data: dict[str, tuple[float, Any]] = {}
        self._lock = threading.Lock()
        self._max = max_items

    def get(self, key: str) -> Any | None:
        with self._lock:
            item = self._data.get(key)
            if not item:
                return None
            expires, value = item
            if expires < time.monotonic():
                self._data.pop(key, None)
                return None
            return value

    def put(self, key: str, value: Any, ttl: float) -> Any:
        with self._lock:
            if len(self._data) >= self._max:
                # Remove expired, then oldest handful. Bounded memory matters
                # more than perfect LRU behaviour here.
                now = time.monotonic()
                for k in [k for k, (e, _) in self._data.items() if e < now][:100]:
                    self._data.pop(k, None)
                while len(self._data) >= self._max:
                    self._data.pop(next(iter(self._data)))
            self._data[key] = (time.monotonic() + ttl, value)
            return value


cache = TTLCache()


def _rate_wait() -> None:
    global next_token_at
    with rate_lock:
        now = time.monotonic()
        wait = max(0.0, next_token_at - now)
        next_token_at = max(now, next_token_at) + 1.0 / RATE_PER_SECOND
    if wait:
        time.sleep(wait)


def _call(fn, *args, **kwargs):
    with sem:
        _rate_wait()
        return fn(*args, **kwargs)


async def _call_async(fn, *args, **kwargs):
    return await asyncio.to_thread(_call, fn, *args, **kwargs)


def _auth(token: str | None) -> None:
    if token != TOKEN:
        raise HTTPException(status_code=401, detail="invalid internal token")


JP_EXCHANGES = {"JPX", "TYO", "OSA"}
# Yahoo exchange codes for the supported US primary/common-stock venues. They must
# equal rules.Exchanges in the server, which refuses other venues (a test compares).
# OTC/PNK and non-US venues are intentionally absent.
US_EXCHANGES = {"NYQ", "NMS", "NGM", "NCM", "ASE", "AMEX", "PCX", "BTS", "NYSE", "NASDAQ", "NYSEAMERICAN"}


def _market(symbol: str, exchange: str | None = None) -> str:
    """Resolve only the product markets JP/US (plus FX transport).

    Explicit provider exchange metadata wins over a symbol suffix. Unknown
    venues return "" so callers never relabel Toronto/other listings as US.
    """
    if symbol in ("USDJPY=X", "JPY=X"):
        return "FX"
    ex = (exchange or "").strip().upper()
    if ex in JP_EXCHANGES:
        return "JP"
    if ex in US_EXCHANGES:
        return "US"
    if ex:
        return ""
    if symbol.endswith(".T"):
        return "JP"
    if symbol.endswith("=X"):
        return "FX"
    return ""


def _local_symbol(symbol: str) -> str:
    return symbol[:-2] if symbol.endswith(".T") else symbol


def _currency(symbol: str, data: Any) -> str:
    """The currency the provider reports, or "" when it is not known.

    Never guess from the lack of a suffix: that labelled Seoul prices in won as
    dollars. The server refuses prices without a currency.
    """
    reported = data.get("currency") if isinstance(data, dict) else None
    if reported:
        return str(reported)
    return "JPY" if symbol.endswith(".T") or symbol in ("USDJPY=X", "JPY=X") else ""


def _history_currency(ticker: Any, symbol: str) -> str:
    """Currency from the chart response that the last history() call loaded."""
    try:
        return _currency(symbol, ticker.get_history_metadata())
    except Exception as exc:
        log.warning("history metadata %s: %s", symbol, exc)
        return _currency(symbol, None)


def _quote_from_info(symbol: str, info: dict[str, Any], fetched_at: str) -> dict[str, Any]:
    exchange = info.get("exchange") or ""
    market_time = _iso_epoch(info.get("regularMarketTime"))
    if not market_time:
        # A quote with no provider timestamp can still be a valid last value,
        # but we must label its time as unknown rather than invent one.
        market_time = ""
    price = _num(info.get("regularMarketPrice"))
    if price is None:
        price = _num(info.get("currentPrice"))
    return {
        "symbol": symbol,
        "market": _market(symbol, exchange),
        "price": price or "0",
        "previousClose": _num(info.get("regularMarketPreviousClose") or info.get("previousClose")) or "0",
        "dayHigh": _num(info.get("dayHigh")) or "0",
        "dayLow": _num(info.get("dayLow")) or "0",
        "volume": _intstr(info.get("volume") or info.get("regularMarketVolume")),
        "currency": _currency(symbol, info),
        "marketTime": market_time,
        "providerTime": market_time,
        "marketState": str(info.get("marketState") or ""),
        "priceBasis": "TRADED",
        "source": f"{PROVIDER}@{YF_VERSION}",
        "stale": False,
        "name": info.get("longName") or info.get("shortName") or _local_symbol(symbol),
        "exchange": exchange,
        "quoteType": info.get("quoteType") or "EQUITY",
    }


def _fetch_quote(symbol: str) -> tuple[dict[str, Any] | None, dict[str, Any] | None]:
    fetched_at = _now()
    cached = cache.get(f"quote:{symbol}")
    if cached:
        return cached, None
    try:
        t = yf.Ticker(symbol)
        info = _call(lambda: t.info)
        if not info or not isinstance(info, dict):
            raise RuntimeError("empty info")
        quote = _quote_from_info(symbol, info, fetched_at)
        # The server refuses a quote whose market is not certain, so an incomplete
        # answer without an exchange needs the fallback too.
        if quote["price"] == "0" or not quote["marketTime"] or not (quote["exchange"] or quote["market"]):
            # Fall back to fast_info plus the last intraday bar's timestamp.
            try:
                fi = _call(lambda: t.fast_info)
                if not quote["exchange"]:
                    quote["exchange"] = str(getattr(fi, "exchange", "") or "")
                    quote["market"] = _market(symbol, quote["exchange"])
                price = _num(getattr(fi, "last_price", None))
                prev = _num(getattr(fi, "previous_close", None))
                if price and price != "0":
                    quote["price"] = price
                    quote["previousClose"] = prev or quote["previousClose"]
                    quote["currency"] = str(getattr(fi, "currency", quote["currency"]) or quote["currency"])
                hist = _call(lambda: t.history(period="1d", interval="1m", auto_adjust=False, prepost=False))
                if hist is not None and len(hist) > 0:
                    quote["marketTime"] = _iso_index(hist.index[-1]) or quote["marketTime"]
                    quote["providerTime"] = quote["marketTime"]
                    quote["price"] = _num(hist["Close"].iloc[-1]) or quote["price"]
                    quote["volume"] = _intstr(hist["Volume"].sum()) if "Volume" in hist else quote["volume"]
            except Exception as exc:
                log.warning("quote fallback %s: %s", symbol, exc)
        if quote["price"] == "0" or not quote["marketTime"]:
            raise RuntimeError("provider did not return a timestamped positive price")
        cache.put(f"quote:{symbol}", quote, QUOTE_TTL)
        return quote, None
    except Exception as exc:
        return None, {"symbol": symbol, "code": "QUOTE_UNAVAILABLE", "message": str(exc)[:300]}


def _parse_symbols(raw: str) -> list[str]:
    out: list[str] = []
    for x in raw.split(","):
        x = x.strip()
        if x and x not in out:
            out.append(x)
    if len(out) > 60:
        raise HTTPException(status_code=400, detail="too many symbols")
    return out


def _stream_recent() -> bool:
    if not STREAM_LAST_DELIVERY_AT:
        return False
    try:
        last = datetime.fromisoformat(STREAM_LAST_DELIVERY_AT.replace("Z", "+00:00"))
        return (datetime.now(timezone.utc) - last).total_seconds() <= 600
    except Exception:
        return False


@app.get("/internal/health")
async def health():
    return {
        "ok": True,
        "collectorVersion": COLLECTOR_VERSION,
        "provider": PROVIDER,
        "providerVersion": YF_VERSION,
        "capability": {
            "quoteStream": _stream_recent(),
            "streamAvailable": AsyncWebSocket is not None,
            "streamLastDeliveryAt": STREAM_LAST_DELIVERY_AT or "",
            "streamDeliveries": STREAM_DELIVERIES,
            "streamNote": "quoteStream is automatic: true only after a provider stream quote was delivered within the last 10 minutes. It is not set by a static deployment flag; REST polling remains the fallback.",
            "history": True,
            "fx": True,
            "ranking": True,
            "company": True,
            "events": True,
            "provider": PROVIDER,
            "providerVersion": YF_VERSION,
        },
    }


@app.get("/internal/quotes")
async def quotes(
    symbols: str = Query(..., description="comma-separated Yahoo symbols"),
    x_internal_token: str | None = Header(default=None),
):
    _auth(x_internal_token)
    syms = _parse_symbols(symbols)
    results: list[dict[str, Any]] = []
    errors: list[dict[str, Any]] = []
    tasks = [asyncio.create_task(asyncio.to_thread(_fetch_quote, s)) for s in syms]
    for task in asyncio.as_completed(tasks):
        q, e = await task
        if q:
            results.append(q)
        if e:
            errors.append(e)
    # Stable order helps deterministic ingestion tests.
    order = {s: i for i, s in enumerate(syms)}
    results.sort(key=lambda q: order.get(q["symbol"], 999))
    errors.sort(key=lambda e: order.get(e["symbol"], 999))
    return {
        "quotes": results,
        "errors": errors,
        "providerVersion": YF_VERSION,
        "fetchedAt": _now(),
        "capability": (await health())["capability"],
    }


@app.get("/internal/search")
async def search(
    q: str = Query(..., min_length=1, max_length=80),
    market: str | None = Query(default=None),
    x_internal_token: str | None = Header(default=None),
):
    _auth(x_internal_token)
    if market not in (None, "JP", "US"):
        raise HTTPException(status_code=400, detail="market must be JP or US")
    key = f"search:{market}:{q.lower()}"
    if cached := cache.get(key):
        return {"results": cached, "errors": []}
    try:
        result = await _call_async(lambda: yf.Search(q, max_results=25, news_count=0, enable_fuzzy_query=True))
        quotes = getattr(result, "quotes", None) or []
        out = []
        for item in quotes:
            symbol = item.get("symbol")
            qtype = (item.get("quoteType") or "").upper()
            if not symbol or qtype != "EQUITY":
                continue
            mk = _market(symbol, item.get("exchange"))
            if mk not in ("JP", "US") or (market and mk != market):
                continue
            out.append({
                "symbol": symbol,
                "market": mk,
                "exchange": item.get("exchange") or "",
                "name": item.get("longname") or item.get("shortname") or _local_symbol(symbol),
                "currency": "JPY" if mk == "JP" else "USD",
                "quoteType": qtype,
                "provider": PROVIDER,
                "providerVersion": YF_VERSION,
            })
        cache.put(key, out, 300)
        return {"results": out, "errors": []}
    except Exception as exc:
        return {"results": [], "errors": [{"symbol": "", "code": "SEARCH_FAILED", "message": str(exc)[:300]}]}


RANGE_MAP = {
    "1d": "1d", "5d": "5d", "1mo": "1mo", "3mo": "3mo", "6mo": "6mo",
    "1y": "1y", "2y": "2y", "5y": "5y", "10y": "10y", "ytd": "ytd", "max": "max",
}
INTERVAL_MAP = {
    "1m": "1m", "2m": "2m", "5m": "5m", "15m": "15m", "30m": "30m",
    "60m": "60m", "90m": "90m", "1h": "60m", "1d": "1d", "5d": "5d",
    "1wk": "1wk", "1mo": "1mo", "3mo": "3mo",
}


@app.get("/internal/bars")
async def bars(
    symbol: str = Query(...),
    range: str = Query(default="3mo"),
    interval: str = Query(default="1d"),
    adjusted: bool = Query(default=False),
    x_internal_token: str | None = Header(default=None),
):
    _auth(x_internal_token)
    if range not in RANGE_MAP:
        raise HTTPException(status_code=400, detail="unsupported range")
    if interval not in INTERVAL_MAP:
        raise HTTPException(status_code=400, detail="unsupported interval")
    key = f"bars:{symbol}:{range}:{interval}:{adjusted}"
    cached = cache.get(key)
    if cached:
        return cached
    try:
        t = yf.Ticker(symbol)

        def load():
            loaded = t.history(period=RANGE_MAP[range], interval=INTERVAL_MAP[interval],
                               auto_adjust=False, actions=True, prepost=False, timeout=20)
            return loaded, _history_currency(t, symbol)

        df, currency = await _call_async(load)
        if df is None or len(df) == 0:
            return {"symbol": symbol, "interval": interval, "range": range, "adjusted": adjusted,
                    "priceBasis": "UNKNOWN", "currency": _currency(symbol, None),
                    "provider": PROVIDER, "fetchedAt": _now(), "bars": [], "errors": [
                        {"symbol": symbol, "code": "NO_DATA", "message": "provider returned no bars (unlisted range or closed market)"}
                    ], "quarantined": 0}
        out = []
        for idx, row in df.iterrows():
            close = float(row["Close"])
            adj = float(row["Adj Close"]) if "Adj Close" in row and math.isfinite(float(row["Adj Close"])) else None
            scale = (adj / close) if adjusted and adj and close else 1.0
            out.append({
                "t": _iso_index(idx),
                "o": _num(float(row["Open"]) * scale),
                "h": _num(float(row["High"]) * scale),
                "l": _num(float(row["Low"]) * scale),
                "c": _num(float(row["Close"]) * scale),
                "adjClose": _num(adj) if adj is not None else None,
                "v": _intstr(row.get("Volume", 0)),
                "dividend": _num(row.get("Dividends", 0)) or "0",
                "split": _num(row.get("Stock Splits", 0)) or "0",
            })
        basis = "TOTAL_RETURN_ADJUSTED" if adjusted else "SPLIT_ADJUSTED"
        result = {
            "symbol": symbol, "interval": interval, "range": range, "adjusted": adjusted,
            "priceBasis": basis, "currency": currency, "provider": PROVIDER, "fetchedAt": _now(),
            "bars": out, "errors": [], "quarantined": 0,
            "capability": {"history": True, "provider": PROVIDER, "providerVersion": YF_VERSION},
        }
        cache.put(key, result, 30 if interval in ("1m", "2m", "5m") else 300)
        return result
    except Exception as exc:
        return {"symbol": symbol, "interval": interval, "range": range, "adjusted": adjusted,
                "priceBasis": "UNKNOWN", "currency": _currency(symbol, None),
                "provider": PROVIDER, "fetchedAt": _now(), "bars": [], "quarantined": 0,
                "errors": [{"symbol": symbol, "code": "BARS_FAILED", "message": str(exc)[:300]}]}


COMPANY_FIELDS = [
    "longName", "shortName", "sector", "industry", "country", "website", "longBusinessSummary",
    "marketCap", "enterpriseValue", "trailingPE", "forwardPE", "priceToBook", "beta",
    "dividendYield", "trailingAnnualDividendRate", "fiftyTwoWeekHigh", "fiftyTwoWeekLow",
    "fiftyDayAverage", "twoHundredDayAverage", "fullTimeEmployees", "currency", "exchange",
    "quoteType", "regularMarketPrice", "regularMarketTime", "marketState",
]


@app.get("/internal/company")
async def company(
    symbol: str = Query(...),
    x_internal_token: str | None = Header(default=None),
):
    _auth(x_internal_token)
    key = f"company:{symbol}"
    if cached := cache.get(key):
        return cached
    try:
        t = yf.Ticker(symbol)
        info = await _call_async(lambda: t.info)
        data = {k: _safe(info.get(k)) for k in COMPANY_FIELDS if info.get(k) is not None}
        data["earningsTimestamp"] = _iso_epoch(info.get("earningsTimestamp"))
        data["exDividendDate"] = _iso_epoch(info.get("exDividendDate"))
        data["dividendDate"] = _iso_epoch(info.get("dividendDate"))
        result = {"symbol": symbol, "data": data, "provider": PROVIDER, "fetchedAt": _now(),
                  "available": bool(data), "errors": [] if data else [
                      {"symbol": symbol, "code": "COMPANY_UNAVAILABLE", "message": "no company fields returned"}]}
        cache.put(key, result, 86400)
        return result
    except Exception as exc:
        return {"symbol": symbol, "data": {}, "provider": PROVIDER, "fetchedAt": _now(),
                "available": False, "errors": [{"symbol": symbol, "code": "COMPANY_FAILED", "message": str(exc)[:300]}]}


@app.get("/internal/events")
async def events(
    symbol: str = Query(...),
    x_internal_token: str | None = Header(default=None),
):
    _auth(x_internal_token)
    key = f"events:{symbol}"
    if cached := cache.get(key):
        return cached
    earnings: list[dict[str, Any]] = []
    dividends: list[dict[str, Any]] = []
    errors: list[dict[str, Any]] = []
    try:
        t = yf.Ticker(symbol)
        try:
            cal = await _call_async(lambda: t.calendar)
            if isinstance(cal, dict):
                ed = cal.get("Earnings Date") or cal.get("EarningsDate")
                if isinstance(ed, (list, tuple)):
                    for d in ed:
                        earnings.append({"date": _safe(d), "type": "EARNINGS", "estimated": True, "source": PROVIDER})
                elif ed:
                    earnings.append({"date": _safe(ed), "type": "EARNINGS", "estimated": True, "source": PROVIDER})
                exd = cal.get("Ex-Dividend Date") or cal.get("ExDividendDate")
                if exd:
                    dividends.append({"exDate": _safe(exd), "paymentDate": _safe(cal.get("Dividend Date") or cal.get("DividendDate")),
                                      "amount": None, "type": "DIVIDEND_SCHEDULE", "source": PROVIDER})
        except Exception as exc:
            errors.append({"symbol": symbol, "code": "CALENDAR_FAILED", "message": str(exc)[:300]})
        try:
            div = await _call_async(lambda: t.dividends)
            if div is not None and len(div) > 0:
                for idx, amount in div.tail(12).items():
                    dividends.append({"exDate": _iso_index(idx), "paymentDate": None, "amount": _num(amount),
                                      "type": "DIVIDEND_HISTORY", "source": PROVIDER})
        except Exception as exc:
            errors.append({"symbol": symbol, "code": "DIVIDENDS_FAILED", "message": str(exc)[:300]})
        result = {"symbol": symbol, "earnings": earnings, "dividends": dividends,
                  "provider": PROVIDER, "fetchedAt": _now(),
                  "note": "Dividend payment dates may be unknown; schedules never create cash.", "errors": errors}
        # A partial answer must not stand in for "no events" for hours.
        cache.put(key, result, PARTIAL_TTL if errors else 21600)
        return result
    except Exception as exc:
        return {"symbol": symbol, "earnings": [], "dividends": [], "provider": PROVIDER,
                "fetchedAt": _now(), "errors": [{"symbol": symbol, "code": "EVENTS_FAILED", "message": str(exc)[:300]}]}


def _screener_query(market: str, preset: str, min_price: str, max_price: str, min_change: str,
                    max_change: str, min_volume: str, sector: str):
    from yfinance import EquityQuery
    conditions = []
    if market == "JP":
        conditions.append(EquityQuery("is-in", ["exchange", "JPX"]))
    else:
        # The Yahoo screener's US region covers NYSE/Nasdaq/AMEX ordinary
        # equities. We filter quoteType again below.
        conditions.append(EquityQuery("eq", ["region", "us"]))
    def add(operator: str, field: str, raw: str):
        if raw:
            try:
                conditions.append(EquityQuery(operator, [field, float(raw)]))
            except Exception:
                raise HTTPException(status_code=400, detail=f"invalid ranking filter {field}")
    add("gte", "intradayprice", min_price)
    add("lte", "intradayprice", max_price)
    add("gte", "percentchange", min_change)
    add("lte", "percentchange", max_change)
    add("gte", "dayvolume", min_volume)
    if preset == "gainers":
        conditions.append(EquityQuery("gt", ["percentchange", 0]))
    elif preset == "losers":
        conditions.append(EquityQuery("lt", ["percentchange", 0]))
    elif preset in ("volume", "active"):
        if not min_volume:
            conditions.append(EquityQuery("gt", ["dayvolume", 100000]))
    if sector:
        conditions.append(EquityQuery("is-in", ["sector", sector]))
    return EquityQuery("and", conditions)


@app.get("/internal/rankings")
async def rankings(
    market: str = Query(default="US"),
    preset: str = Query(default="gainers"),
    minPrice: str = Query(default=""),
    maxPrice: str = Query(default=""),
    minChange: str = Query(default=""),
    maxChange: str = Query(default=""),
    minVolume: str = Query(default=""),
    sector: str = Query(default=""),
    sort: str = Query(default=""),
    limit: int = Query(default=50, ge=1, le=250),
    x_internal_token: str | None = Header(default=None),
):
    _auth(x_internal_token)
    if market not in ("JP", "US"):
        raise HTTPException(status_code=400, detail="market must be JP or US")
    if preset not in ("gainers", "losers", "volume", "active", "custom"):
        raise HTTPException(status_code=400, detail="unsupported preset")
    key = "rankings:" + "|".join([market, preset, minPrice, maxPrice, minChange, maxChange, minVolume, sector, sort, str(limit)])
    cached = cache.get(key)
    if cached:
        return cached
    sort_field = sort or ("dayvolume" if preset in ("volume", "active", "custom") else "percentchange")
    if sort_field not in ("percentchange", "dayvolume", "intradayprice"):
        sort_field = "percentchange"
    sort_asc = preset == "losers"
    try:
        q = _screener_query(market, preset, minPrice, maxPrice, minChange, maxChange, minVolume, sector)
        result = await _call_async(lambda: yf.screen(q, size=limit, sortField=sort_field, sortAsc=sort_asc))
        quotes = result.get("quotes", []) if isinstance(result, dict) else []
        items = []
        for q0 in quotes:
            qtype = (q0.get("quoteType") or "").upper()
            if qtype != "EQUITY":
                continue
            sym = q0.get("symbol") or ""
            if not sym:
                continue
            mk = _market(sym, q0.get("exchange"))
            if mk != market:
                continue
            items.append({
                "symbol": sym, "market": mk,
                "name": q0.get("longName") or q0.get("shortName") or _local_symbol(sym),
                "exchange": q0.get("exchange") or "",
                "currency": q0.get("currency") or ("JPY" if mk == "JP" else "USD"),
                "quoteType": qtype,
                "price": _num(q0.get("regularMarketPrice")) or "0",
                "changePercent": _num(q0.get("regularMarketChangePercent")) or "0",
                "volume": _intstr(q0.get("regularMarketVolume") or q0.get("dayvolume")),
                "marketCap": _num(q0.get("marketCap")) or "0",
                "marketTime": _iso_epoch(q0.get("regularMarketTime")) or "",
            })
        payload = {
            "market": market, "preset": preset,
            "universe": "JPX ordinary equities" if market == "JP" else "US region ordinary equities",
            "provider": PROVIDER, "fetchedAt": _now(),
            "asOf": _now(), "total": int(result.get("total", len(items))) if isinstance(result, dict) else len(items),
            "items": items,
            "note": "Ranking universe is the provider screener, not only instruments viewed in this app; quote delay follows the provider.",
        }
        cache.put(key, payload, 60)
        return payload
    except HTTPException:
        raise
    except Exception as exc:
        return {"market": market, "preset": preset, "provider": PROVIDER, "fetchedAt": _now(),
                "universe": "unavailable", "asOf": _now(), "total": 0, "items": [],
                "errors": [{"symbol": "", "code": "RANKING_FAILED", "message": str(exc)[:300]}]}


@app.get("/internal/stream")
async def stream(
    symbols: str = Query(...),
    x_internal_token: str | None = Header(default=None),
):
    """Optional quote stream. The Go ingestion contract can consume this, but
    the health capability stays false until a deployment proves market message
    delivery. A managed listen task is required: subscribe() alone only sends
    the subscription frame."""
    _auth(x_internal_token)
    syms = _parse_symbols(symbols)

    async def gen() -> AsyncIterator[bytes]:
        if AsyncWebSocket is None:
            yield b'{"type":"error","code":"STREAM_UNSUPPORTED"}\n'
            return
        while True:
            queue: asyncio.Queue[dict[str, Any]] = asyncio.Queue(maxsize=1000)
            ws = AsyncWebSocket(verbose=False)

            async def handler(msg: Any) -> None:
                global STREAM_LAST_DELIVERY_AT, STREAM_LAST_SYMBOL, STREAM_DELIVERIES
                try:
                    if isinstance(msg, bytes):
                        msg = json.loads(msg.decode())
                    if isinstance(msg, str):
                        msg = json.loads(msg)
                    if isinstance(msg, dict):
                        # Bounded queue provides backpressure; do not grow
                        # memory without limit on a slow client/provider.
                        STREAM_LAST_DELIVERY_AT = _now()
                        STREAM_LAST_SYMBOL = str(msg.get("id") or "")
                        STREAM_DELIVERIES += 1
                        await queue.put({"type": "quote", "symbol": msg.get("id"), "data": _safe(msg), "receivedAt": _now()})
                except Exception as exc:
                    log.warning("stream message dropped: %s", exc)

            listen_task: asyncio.Task | None = None
            try:
                await ws.subscribe(syms)
                listen_task = asyncio.create_task(ws.listen(handler))
                yield json.dumps({"type": "subscribed", "symbols": syms,
                                  "note": "managed listen task; provider delivery is not guaranteed"}).encode() + b"\n"
                while True:
                    get_task = asyncio.create_task(queue.get())
                    done, _ = await asyncio.wait({get_task, listen_task}, timeout=20, return_when=asyncio.FIRST_COMPLETED)
                    if listen_task in done:
                        if not get_task.done():
                            get_task.cancel()
                        exc = listen_task.exception()
                        if exc is not None:
                            yield json.dumps({"type": "error", "code": "STREAM_FAILED", "message": str(exc)[:300]}).encode() + b"\n"
                        break
                    if get_task in done:
                        yield json.dumps(get_task.result()).encode() + b"\n"
                    else:
                        get_task.cancel()
                        yield b'{"type":"heartbeat"}\n'
            except asyncio.CancelledError:
                raise
            except Exception as exc:
                yield json.dumps({"type": "error", "code": "STREAM_FAILED", "message": str(exc)[:300]}).encode() + b"\n"
            finally:
                if listen_task is not None and not listen_task.done():
                    listen_task.cancel()
                    try:
                        await listen_task
                    except BaseException:
                        pass
                try:
                    await ws.close()
                except Exception:
                    pass
            # Reconnect with a bounded delay. The caller may close the stream;
            # cancellation is propagated above.
            await asyncio.sleep(1)

    return StreamingResponse(gen(), media_type="application/x-ndjson", headers={"Cache-Control": "no-store"})


@app.get("/internal/corporate-actions")
async def corporate_actions(
    symbol: str = Query(...),
    x_internal_token: str | None = Header(default=None),
):
    """Provider splits/dividends. A dividend payment date is emitted only when
    the provider exposes one; history ex-dates are not payment dates."""
    _auth(x_internal_token)
    key = f"corpactions:{symbol}"
    if cached := cache.get(key):
        return cached
    actions: list[dict[str, Any]] = []
    try:
        t = yf.Ticker(symbol)
        splits = await _call_async(lambda: t.splits)
        currency = await asyncio.to_thread(_history_currency, t, symbol)
        if splits is not None:
            for idx, ratio in splits.tail(30).items():
                try:
                    actions.append({"type": "SPLIT", "exDate": _iso_index(idx)[:10], "ratio": _num(ratio) or "1",
                                    "source": PROVIDER, "currency": currency})
                except Exception as exc:
                    log.warning("split row %s: %s", symbol, exc)
        # The server skips dividends without a currency, so ask again soon.
        partial = not currency
        dividends = await _call_async(lambda: t.dividends)
        if dividends is not None:
            for idx, amount in dividends.tail(30).items():
                try:
                    actions.append({"type": "DIVIDEND", "exDate": _iso_index(idx)[:10], "amount": _num(amount) or "0",
                                    "currency": currency, "source": PROVIDER, "payDate": None})
                except Exception as exc:
                    log.warning("dividend row %s: %s", symbol, exc)
        try:
            cal = await _call_async(lambda: t.calendar)
            if isinstance(cal, dict):
                exd = cal.get("Ex-Dividend Date") or cal.get("ExDividendDate")
                pay = cal.get("Dividend Date") or cal.get("DividendDate")
                if exd:
                    actions.append({"type": "DIVIDEND", "exDate": _safe(exd), "amount": None,
                                    "payDate": _safe(pay) if pay else None, "currency": currency, "source": PROVIDER})
        except Exception as exc:
            # Splits and past dividends stay usable; only the payment date is missing.
            partial = True
            log.warning("dividend calendar %s: %s", symbol, exc)
        result = {"symbol": symbol, "actions": actions, "provider": PROVIDER, "fetchedAt": _now(), "errors": []}
        cache.put(key, result, PARTIAL_TTL if partial else 21600)
        return result
    except Exception as exc:
        return {"symbol": symbol, "actions": [], "provider": PROVIDER, "fetchedAt": _now(),
                "errors": [{"symbol": symbol, "code": "CORPORATE_ACTIONS_FAILED", "message": str(exc)[:300]}]}
