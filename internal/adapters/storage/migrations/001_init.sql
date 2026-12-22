-- kabu-sim initial schema. All monetary/quantity values are decimal strings.
-- Timestamps are UTC RFC3339 strings. Dates are market-local YYYY-MM-DD.

CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  email TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  created_at TEXT NOT NULL,
  disabled_at TEXT
);

CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT '',
  revoked_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id, expires_at);

CREATE TABLE IF NOT EXISTS user_settings (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  density TEXT NOT NULL DEFAULT 'BEGINNER',
  notifications_json TEXT NOT NULL DEFAULT '{}',
  daily_summary INTEGER NOT NULL DEFAULT 0,
  timezone TEXT NOT NULL DEFAULT 'Asia/Tokyo',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS accounts (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  mode TEXT NOT NULL CHECK (mode IN ('EASY','FULL')),
  initial_currency TEXT NOT NULL DEFAULT 'JPY',
  rule_profile TEXT NOT NULL,
  rule_version TEXT NOT NULL,
  version INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_accounts_user ON accounts(user_id, created_at);

CREATE TABLE IF NOT EXISTS portfolio_daily (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  day TEXT NOT NULL,
  captured_at_ns INTEGER NOT NULL,
  total_assets_jpy TEXT NOT NULL,
  funding_jpy TEXT NOT NULL,
  estimated INTEGER NOT NULL,
  PRIMARY KEY(user_id, day)
);

CREATE TABLE IF NOT EXISTS account_mode_history (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  from_mode TEXT NOT NULL,
  to_mode TEXT NOT NULL,
  rule_profile TEXT NOT NULL,
  rule_version TEXT NOT NULL,
  effective_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS account_performance (
  account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  cumulative_factor TEXT NOT NULL,
  base_equity_jpy TEXT NOT NULL,
  initial_deposit_jpy TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cash_balances (
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  currency TEXT NOT NULL CHECK (currency IN ('JPY','USD')),
  amount TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (account_id, currency)
);

CREATE TABLE IF NOT EXISTS holdings (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  name TEXT NOT NULL,
  market TEXT NOT NULL CHECK (market IN ('JP','US')),
  currency TEXT NOT NULL,
  quantity TEXT NOT NULL,
  avg_cost TEXT NOT NULL,
  cost_basis_native TEXT NOT NULL,
  transferred_value_jpy TEXT NOT NULL DEFAULT '0',
  transferred_quantity TEXT NOT NULL DEFAULT '0',
  transfer_count INTEGER NOT NULL DEFAULT 0,
  opened_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (account_id, instrument_id)
);
CREATE INDEX IF NOT EXISTS idx_holdings_account ON holdings(account_id);

CREATE TABLE IF NOT EXISTS holding_movements (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  holding_id TEXT NOT NULL,
  instrument_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  quantity TEXT NOT NULL,
  price TEXT NOT NULL DEFAULT '0',
  avg_cost_after TEXT NOT NULL,
  ref_type TEXT NOT NULL DEFAULT '',
  ref_id TEXT NOT NULL DEFAULT '',
  operation_seq INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_holding_movements_account ON holding_movements(account_id, created_at);

CREATE TABLE IF NOT EXISTS ledger_entries (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  currency TEXT NOT NULL,
  amount TEXT NOT NULL,
  amount_jpy TEXT NOT NULL DEFAULT '',
  instrument_id TEXT NOT NULL DEFAULT '',
  quantity TEXT NOT NULL DEFAULT '0',
  ref_type TEXT NOT NULL DEFAULT '',
  ref_id TEXT NOT NULL DEFAULT '',
  memo TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ledger_account ON ledger_entries(account_id, created_at);

CREATE TABLE IF NOT EXISTS instruments (
  id TEXT PRIMARY KEY,
  market TEXT NOT NULL CHECK (market IN ('JP','US')),
  exchange TEXT NOT NULL,
  local_symbol TEXT NOT NULL,
  provider_symbol TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  currency TEXT NOT NULL,
  quote_type TEXT NOT NULL DEFAULT 'EQUITY',
  lot_size TEXT NOT NULL,
  active INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  name_en TEXT NOT NULL DEFAULT '',
  segment TEXT NOT NULL DEFAULT '',
  sector TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_instruments_name ON instruments(name);
-- JPX listed-company file: Japanese names and classifications by local code.
CREATE TABLE IF NOT EXISTS jp_listings (
  code TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  segment TEXT NOT NULL DEFAULT '',
  sector TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_instruments_market ON instruments(market, quote_type);
CREATE INDEX IF NOT EXISTS idx_instruments_local ON instruments(local_symbol);

CREATE TABLE IF NOT EXISTS quotes (
  instrument_id TEXT PRIMARY KEY,
  price TEXT NOT NULL,
  previous_close TEXT NOT NULL DEFAULT '0',
  day_high TEXT NOT NULL DEFAULT '0',
  day_low TEXT NOT NULL DEFAULT '0',
  volume TEXT NOT NULL DEFAULT '0',
  currency TEXT NOT NULL,
  market_time TEXT NOT NULL,
  provider_time TEXT NOT NULL,
  received_at TEXT NOT NULL,
  source TEXT NOT NULL,
  price_basis TEXT NOT NULL,
  market_state TEXT NOT NULL DEFAULT '',
  daily_time TEXT NOT NULL DEFAULT '',
  stale INTEGER NOT NULL DEFAULT 0,
  raw_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS observations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  instrument_id TEXT NOT NULL,
  price TEXT NOT NULL,
  currency TEXT NOT NULL,
  market_time TEXT NOT NULL,
  provider_time TEXT NOT NULL,
  received_at TEXT NOT NULL,
  source TEXT NOT NULL,
  price_basis TEXT NOT NULL,
  stale INTEGER NOT NULL DEFAULT 0
);
DROP INDEX IF EXISTS idx_observations_instrument;
CREATE INDEX IF NOT EXISTS idx_observations_market ON observations(instrument_id, market_time);
CREATE INDEX IF NOT EXISTS idx_observations_time ON observations(received_at);

CREATE TABLE IF NOT EXISTS bars_cache (
  instrument_id TEXT NOT NULL,
  interval TEXT NOT NULL,
  range TEXT NOT NULL,
  adjusted INTEGER NOT NULL,
  price_basis TEXT NOT NULL,
  data_json TEXT NOT NULL,
  provider TEXT NOT NULL,
  fetched_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  PRIMARY KEY (instrument_id, interval, range, adjusted)
);

CREATE TABLE IF NOT EXISTS company_cache (
  instrument_id TEXT PRIMARY KEY,
  data_json TEXT NOT NULL,
  provider TEXT NOT NULL,
  fetched_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS ranking_cache (
  cache_key TEXT PRIMARY KEY,
  data_json TEXT NOT NULL,
  provider TEXT NOT NULL,
  fetched_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS instrument_views (
  user_id TEXT NOT NULL,
  instrument_id TEXT NOT NULL,
  viewed_at TEXT NOT NULL,
  PRIMARY KEY (user_id, instrument_id)
);

CREATE TABLE IF NOT EXISTS watchlist (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  added_at TEXT NOT NULL,
  PRIMARY KEY (user_id, instrument_id)
);

CREATE TABLE IF NOT EXISTS orders (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  name TEXT NOT NULL,
  market TEXT NOT NULL,
  currency TEXT NOT NULL,
  side TEXT NOT NULL CHECK (side IN ('BUY','SELL')),
  product TEXT NOT NULL CHECK (product IN ('CASH','MARGIN')),
  effect TEXT NOT NULL CHECK (effect IN ('OPEN','CLOSE')),
  type TEXT NOT NULL,
  quantity TEXT NOT NULL,
  amount_jpy TEXT NOT NULL DEFAULT '0',
  filled_quantity TEXT NOT NULL DEFAULT '0',
  limit_price TEXT NOT NULL DEFAULT '0',
  stop_price TEXT NOT NULL DEFAULT '0',
  take_profit_price TEXT NOT NULL DEFAULT '0',
  stop_loss_price TEXT NOT NULL DEFAULT '0',
  status TEXT NOT NULL,
  tif TEXT NOT NULL,
  valid_until TEXT,
  mode TEXT NOT NULL,
  settlement_currency TEXT NOT NULL,
  memo TEXT NOT NULL DEFAULT '',
  oco_group TEXT NOT NULL DEFAULT '',
  parent_id TEXT,
  exit_kind TEXT NOT NULL DEFAULT '',
  margin_position_id TEXT NOT NULL DEFAULT '',
  reserved_cash_amount TEXT NOT NULL DEFAULT '0',
  reserved_cash_currency TEXT NOT NULL DEFAULT 'JPY',
  reserved_quantity TEXT NOT NULL DEFAULT '0',
  rule_profile TEXT NOT NULL,
  rule_version TEXT NOT NULL,
  determination TEXT NOT NULL DEFAULT '',
  reject_reason TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  accepted_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  activated_at TEXT,
  triggered_at TEXT,
  expires_at TEXT,
  version INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_orders_account ON orders(account_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_open ON orders(status, instrument_id);
CREATE INDEX IF NOT EXISTS idx_orders_parent ON orders(parent_id);
CREATE INDEX IF NOT EXISTS idx_orders_oco ON orders(oco_group);

CREATE TABLE IF NOT EXISTS order_events (
  id TEXT PRIMARY KEY,
  order_id TEXT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_order_events ON order_events(order_id, created_at);

CREATE TABLE IF NOT EXISTS fills (
  id TEXT PRIMARY KEY,
  order_id TEXT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  side TEXT NOT NULL,
  product TEXT NOT NULL,
  effect TEXT NOT NULL,
  quantity TEXT NOT NULL,
  price TEXT NOT NULL,
  currency TEXT NOT NULL,
  fx_rate TEXT NOT NULL,
  fee_native TEXT NOT NULL,
  fee_jpy TEXT NOT NULL,
  sec_fee_native TEXT NOT NULL DEFAULT '0',
  settlement_currency TEXT NOT NULL,
  settled_amount_jpy TEXT NOT NULL,
  settled_amount TEXT NOT NULL DEFAULT '',
  price_basis TEXT NOT NULL DEFAULT 'UNKNOWN',
  quote_time TEXT NOT NULL,
  market_time TEXT NOT NULL,
  determination TEXT NOT NULL DEFAULT '',
  margin_position_id TEXT NOT NULL DEFAULT '',
  operation_seq INTEGER NOT NULL DEFAULT 0,
  filled_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_fills_order ON fills(order_id);
CREATE INDEX IF NOT EXISTS idx_fills_account ON fills(account_id, filled_at DESC);

CREATE TABLE IF NOT EXISTS reservations (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  order_id TEXT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('CASH','SHARES')),
  currency TEXT NOT NULL,
  amount TEXT NOT NULL DEFAULT '0',
  instrument_id TEXT NOT NULL DEFAULT '',
  quantity TEXT NOT NULL DEFAULT '0',
  margin_position_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_reservations_account ON reservations(account_id, status);
CREATE INDEX IF NOT EXISTS idx_reservations_order ON reservations(order_id);

CREATE TABLE IF NOT EXISTS margin_positions (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  name TEXT NOT NULL,
  market TEXT NOT NULL,
  currency TEXT NOT NULL,
  side TEXT NOT NULL CHECK (side IN ('LONG','SHORT')),
  quantity TEXT NOT NULL,
  entry_price TEXT NOT NULL,
  fx_rate_open TEXT NOT NULL,
  deposit_jpy TEXT NOT NULL,
  accrued_interest_jpy TEXT NOT NULL DEFAULT '0',
  accrued_borrow_jpy TEXT NOT NULL DEFAULT '0',
  realized_pnl_jpy TEXT NOT NULL DEFAULT '0',
  transferred_value_jpy TEXT NOT NULL DEFAULT '0',
  transfer_count INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL CHECK (status IN ('OPEN','CLOSED')),
  rule_profile TEXT NOT NULL,
  rule_version TEXT NOT NULL,
  origin_position_id TEXT NOT NULL DEFAULT '',
  lot_id TEXT NOT NULL DEFAULT '',
  parent_lot_id TEXT NOT NULL DEFAULT '',
  open_order_id TEXT NOT NULL DEFAULT '',
  open_fill_id TEXT NOT NULL DEFAULT '',
  lineage_state TEXT NOT NULL DEFAULT 'EXACT',
  opened_at TEXT NOT NULL,
  original_opened_at TEXT NOT NULL,
  interest_last_accrued_at TEXT,
  closed_at TEXT,
  close_price TEXT,
  close_fx TEXT,
  close_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_margin_positions_account ON margin_positions(account_id, status);
CREATE INDEX IF NOT EXISTS idx_margin_positions_instrument ON margin_positions(instrument_id, status);

CREATE TABLE IF NOT EXISTS margin_states (
  account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  call_status TEXT NOT NULL DEFAULT 'NONE',
  call_deadline TEXT,
  call_reason TEXT NOT NULL DEFAULT '',
  call_market TEXT NOT NULL DEFAULT '',
  negative_equity_jpy TEXT NOT NULL DEFAULT '0',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS transfers (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  from_account_id TEXT NOT NULL,
  to_account_id TEXT NOT NULL,
  status TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  operation_seq INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_transfers_user ON transfers(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS transfer_items (
  id TEXT PRIMARY KEY,
  transfer_id TEXT NOT NULL REFERENCES transfers(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  instrument_id TEXT NOT NULL DEFAULT '',
  currency TEXT NOT NULL DEFAULT '',
  amount TEXT NOT NULL DEFAULT '0',
  quantity TEXT NOT NULL DEFAULT '0',
  margin_position_id TEXT NOT NULL DEFAULT '',
  detail_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS alerts (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  symbol TEXT NOT NULL,
  condition TEXT NOT NULL CHECK (condition IN ('ABOVE','BELOW')),
  price TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  triggered_at TEXT,
  last_price TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_alerts_user ON alerts(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alerts_active ON alerts(enabled, instrument_id);

CREATE TABLE IF NOT EXISTS notifications (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  data_json TEXT NOT NULL DEFAULT '{}',
  dedupe_key TEXT NOT NULL DEFAULT '',
  read_at TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_notifications_user ON notifications(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_notifications_unread ON notifications(user_id, read_at);

CREATE TABLE IF NOT EXISTS chart_prefs (
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  instrument_id TEXT NOT NULL,
  prefs_json TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (account_id, instrument_id, updated_at)
);
CREATE INDEX IF NOT EXISTS idx_chart_prefs ON chart_prefs(account_id, instrument_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS journal_notes (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  account_id TEXT NOT NULL,
  instrument_id TEXT NOT NULL DEFAULT '',
  order_id TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_journal_user ON journal_notes(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS idempotency_keys (
  user_id TEXT NOT NULL,
  key TEXT NOT NULL,
  method TEXT NOT NULL,
  path TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  status INTEGER NOT NULL,
  response_body TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (user_id, key)
);

CREATE TABLE IF NOT EXISTS jobs (
  id TEXT PRIMARY KEY,
  key TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL,
  payload_json TEXT NOT NULL DEFAULT '{}',
  run_at TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  lease_until TEXT,
  last_error TEXT NOT NULL DEFAULT '',
  completed_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_jobs_due ON jobs(completed_at, run_at);

CREATE TABLE IF NOT EXISTS rule_profiles (
  version TEXT PRIMARY KEY,
  profile_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT '',
  detail_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS corporate_actions (
  id TEXT PRIMARY KEY,
  action_key TEXT NOT NULL UNIQUE,
  instrument_id TEXT NOT NULL,
  action_type TEXT NOT NULL CHECK (action_type IN ('SPLIT','DIVIDEND')),
  ex_date TEXT NOT NULL,
  pay_date TEXT,
  ratio TEXT NOT NULL DEFAULT '1',
  cash_amount TEXT NOT NULL DEFAULT '0',
  currency TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'SCHEDULED',
  source TEXT NOT NULL,
  provider_version TEXT NOT NULL DEFAULT '',
  payload_json TEXT NOT NULL DEFAULT '{}',
  discovered_at TEXT NOT NULL,
  applied_at TEXT,
  version INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_corporate_actions_instrument ON corporate_actions(instrument_id, ex_date);

CREATE TABLE IF NOT EXISTS corporate_action_applications (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  account_id TEXT NOT NULL DEFAULT '',
  quantity_before TEXT NOT NULL DEFAULT '0',
  quantity_after TEXT NOT NULL DEFAULT '0',
  price_before TEXT NOT NULL DEFAULT '0',
  price_after TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, entity_type, entity_id)
);

CREATE TABLE IF NOT EXISTS corporate_action_entitlements (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  account_id TEXT NOT NULL,
  instrument_id TEXT NOT NULL,
  quantity TEXT NOT NULL,
  status TEXT NOT NULL,
  cash_created TEXT NOT NULL DEFAULT '0',
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (action_id, account_id)
);

CREATE TABLE IF NOT EXISTS latency_metrics (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  instrument_id TEXT NOT NULL,
  source TEXT NOT NULL,
  path TEXT NOT NULL,
  market_time TEXT NOT NULL,
  received_at TEXT NOT NULL,
  processed_at TEXT NOT NULL,
  provider_lag_ms INTEGER NOT NULL,
  internal_lag_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_latency_time ON latency_metrics(processed_at);

CREATE TABLE IF NOT EXISTS corporate_action_lineage_applications (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  origin_position_id TEXT NOT NULL,
  cash_delta_jpy TEXT NOT NULL DEFAULT '0',
  quantity TEXT NOT NULL DEFAULT '0',
  entry_price TEXT NOT NULL DEFAULT '0',
  deposit_jpy TEXT NOT NULL DEFAULT '0',
  realized_pnl_jpy TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, origin_position_id)
);

CREATE TABLE IF NOT EXISTS margin_accrual_events (
  id TEXT PRIMARY KEY,
  position_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  interest_jpy TEXT NOT NULL DEFAULT '0',
  borrow_jpy TEXT NOT NULL DEFAULT '0',
  operation_seq INTEGER NOT NULL DEFAULT 0,
  accrued_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_margin_accrual_position ON margin_accrual_events(position_id, accrued_at);

CREATE TABLE IF NOT EXISTS margin_collateral_events (
  id TEXT PRIMARY KEY,
  position_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  amount_jpy TEXT NOT NULL,
  ref_id TEXT NOT NULL DEFAULT '',
  operation_seq INTEGER NOT NULL DEFAULT 0,
  event_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_margin_collateral_position ON margin_collateral_events(position_id, event_at);

CREATE TABLE IF NOT EXISTS corporate_action_account_restatements (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  origin_position_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  cash_delta_jpy TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, origin_position_id, account_id)
);

CREATE TABLE IF NOT EXISTS corporate_action_transfer_flow_adjustments (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  origin_position_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  amount_jpy TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, origin_position_id, account_id)
);

CREATE TABLE IF NOT EXISTS corporate_action_transfer_event_adjustments (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  origin_position_id TEXT NOT NULL,
  transfer_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  delta_jpy TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, origin_position_id, transfer_id, account_id)
);

CREATE INDEX IF NOT EXISTS idx_corporate_transfer_event_flow
  ON corporate_action_transfer_event_adjustments(origin_position_id, transfer_id, account_id);

CREATE TABLE IF NOT EXISTS performance_flow_events (
  id TEXT PRIMARY KEY,
  account_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  ref_id TEXT NOT NULL DEFAULT '',
  before_jpy TEXT NOT NULL,
  flow_jpy TEXT NOT NULL,
  after_jpy TEXT NOT NULL,
  applied_adjustment_jpy TEXT NOT NULL DEFAULT '0',
  operation_seq INTEGER NOT NULL DEFAULT 0,
  occurred_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_performance_flow_account ON performance_flow_events(account_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_performance_flow_ref ON performance_flow_events(account_id, ref_id);

CREATE TABLE IF NOT EXISTS performance_flow_margin_facts (
  event_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  origin_position_id TEXT NOT NULL,
  before_jpy TEXT NOT NULL DEFAULT '0',
  after_jpy TEXT NOT NULL DEFAULT '0',
  price TEXT NOT NULL DEFAULT '',
  fx_rate TEXT NOT NULL DEFAULT '1',
  cash_baked_jpy TEXT NOT NULL DEFAULT '0',
  PRIMARY KEY (event_id, account_id, origin_position_id)
);
CREATE INDEX IF NOT EXISTS idx_performance_flow_fact_origin
  ON performance_flow_margin_facts(origin_position_id, account_id);

CREATE TABLE IF NOT EXISTS performance_flow_spot_facts (
  event_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  instrument_id TEXT NOT NULL,
  before_qty TEXT NOT NULL DEFAULT '0',
  after_qty TEXT NOT NULL DEFAULT '0',
  price TEXT NOT NULL DEFAULT '',
  fx_rate TEXT NOT NULL DEFAULT '1',
  split_factor TEXT NOT NULL DEFAULT '1',
  movement_seq INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (event_id, account_id, instrument_id)
);
CREATE INDEX IF NOT EXISTS idx_performance_flow_spot_fact
  ON performance_flow_spot_facts(instrument_id, account_id);

CREATE TABLE IF NOT EXISTS performance_flow_adjustments (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  origin_position_id TEXT NOT NULL DEFAULT '',
  event_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  before_delta_jpy TEXT NOT NULL DEFAULT '0',
  after_delta_jpy TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, origin_position_id, event_id, account_id)
);
CREATE INDEX IF NOT EXISTS idx_performance_flow_adj_event ON performance_flow_adjustments(event_id, account_id);


CREATE TABLE IF NOT EXISTS audit_sequence (
  id INTEGER PRIMARY KEY CHECK (id=1),
  value INTEGER NOT NULL DEFAULT 0
);


CREATE TABLE IF NOT EXISTS margin_origin_accounts (
  origin_position_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  first_seen TEXT NOT NULL,
  PRIMARY KEY (origin_position_id, account_id)
);


CREATE TABLE IF NOT EXISTS margin_accrual_restatements (
  action_id TEXT NOT NULL REFERENCES corporate_actions(id) ON DELETE CASCADE,
  event_id TEXT NOT NULL,
  origin_position_id TEXT NOT NULL,
  account_id TEXT NOT NULL,
  interest_delta_jpy TEXT NOT NULL DEFAULT '0',
  borrow_delta_jpy TEXT NOT NULL DEFAULT '0',
  applied_at TEXT NOT NULL,
  PRIMARY KEY (action_id, event_id, origin_position_id, account_id)
);
