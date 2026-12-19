# kabu-sim

実際の日米株価で売買を練習するペーパートレードアプリ。WebとAndroidで同じ仮想口座を使えます。

かんたんモードは金額指定。本格モードは指値・逆指値・信用・空売りに対応します。複数口座、チャート、価格アラートを利用できます。

[Android APK・サーバーのダウンロード](https://github.com/nico2525nn/kabu-sim/releases/latest)

Androidは署名済みAPKをインストールし、初回画面に[HTTPS化したサーバー](docs/self-host.md#https)のURLを入力してください。

## サーバーを起動

ソースを展開し、Dockerが動く環境で実行します。

```sh
test -f .env || (umask 077; printf 'KABU_COLLECTOR_TOKEN=%s\nKABU_COOKIE_SECURE=false\n' "$(openssl rand -hex 32)" > .env)
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

[ブラウザーで開く](http://127.0.0.1:8080/) · [運用・HTTPS設定](docs/self-host.md) · [取引ルール](docs/rules.md) · [API](api/openapi.yaml)

コードは [MIT](LICENSE)。価格の遅延や収録範囲は提供元に依存します。 [yfinanceのデータ利用案内](https://github.com/ranaroussi/yfinance#readme)
