# サーバー運用

## Docker Compose

ソースのルートで [README](../README.md) のコマンドを実行します。WebとAPIは同じポートにあり、SQLiteはComposeのボリュームに保存されます。

| 設定 | 用途 |
| --- | --- |
| `KABU_HOST_PORT` | ホストのループバックポート。既定は `8080` |
| `KABU_COLLECTOR_TOKEN` | サーバーと価格取得用collectorの共有秘密値。必須。未設定、または公開済みの例の値では、どちらも起動しない |
| `KABU_COOKIE_SECURE` | 既定は `true`（HTTPS用）。HTTPで直接開くローカル利用だけ `false`。それ以外の値では起動しません |

0.2.6以前から更新する場合、`KABU_COOKIE_SECURE` が未設定のときの既定は `false` から `true` に変わりました。HTTPで開いている環境では、`.env` に `KABU_COOKIE_SECURE=false` を追記してください。追記しないと、ログインしても続きません。

起動は `GET /api/v1/health` で確認できます。

## HTTPS

Android配布版はHTTPS接続を使います。リバースプロキシの転送先を `127.0.0.1:8080` に設定し、`KABU_COOKIE_SECURE=true` にしてサーバーを起動します。Androidの「サーバーURL」にはプロキシのURLを入力してください。

Tailscale Serveで共有する場合は、既存の設定と重ならないHTTPSポートを選びます。以下は `10443` が空いている場合の例です。

```sh
tailscale serve status
tailscale serve --bg --https=10443 http://127.0.0.1:8080
```

## Linux amd64配布物

アーカイブを展開し、Python 3.14でcollectorの依存をインストールします。

```sh
python3.14 -m venv .venv
.venv/bin/pip install -r collector/requirements.txt
test -f .env || (umask 077; printf 'KABU_COLLECTOR_TOKEN=%s\nKABU_COOKIE_SECURE=false\n' "$(openssl rand -hex 32)" > .env)
set -a
. ./.env
set +a
COLLECTOR_TOKEN="$KABU_COLLECTOR_TOKEN" .venv/bin/uvicorn app:app --app-dir collector --host 127.0.0.1 --port 8090 &
./kabu-sim serve --addr 127.0.0.1:8080 --web ./web
```

## SQLite

バックアップには `kabu-sim backup --db <DBのパス> --out <保存先>` を使います。復元時はサーバーを止め、現在のDBと同名の `-wal`・`-shm` ファイルも退避し、バックアップをDBのパスに置いてから起動します。
