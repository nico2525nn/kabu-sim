// Package application orchestrates account, market, order and transfer use
// cases. Market data is fetched outside database transactions; ledger changes
// are committed atomically.
package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/domain/money"
	"kabu-sim/internal/domain/rules"
)

type Service struct {
	Store           *storage.Store
	Collector       *marketprovider.Client
	Rules           rules.RuleSet
	Now             func() time.Time
	Events          *Hub
	SessionTTL      time.Duration
	BcryptCost      int
	EasyMaxQuoteAge time.Duration
	FullQuoteMaxAge time.Duration
	// JPListings fetches the exchange listing file; nil disables the sync.
	JPListings func(ctx context.Context) ([]storage.JPListing, error)
	ruleCache  sync.Map
}

// ruleFor resolves the immutable profile recorded on an order/position. A new
// deployment version must never silently reprice an existing order.
func (s *Service) ruleForTx(ctx context.Context, tx *sql.Tx, version string) (rules.RuleSet, error) {
	if version == "" || version == s.Rules.Version {
		return s.Rules, nil
	}
	if v, ok := s.ruleCache.Load(version); ok {
		return v.(rules.RuleSet), nil
	}
	profile, err := s.Store.RuleProfileTx(ctx, tx, version)
	if err == nil {
		s.ruleCache.Store(version, profile)
		return profile, nil
	}
	if version == s.Store.Rules.Version {
		return s.Store.Rules, nil
	}
	return rules.RuleSet{}, err
}

func (s *Service) ruleFor(version string) (rules.RuleSet, error) {
	if version == "" || version == s.Rules.Version {
		return s.Rules, nil
	}
	if v, ok := s.ruleCache.Load(version); ok {
		return v.(rules.RuleSet), nil
	}
	profile, err := s.Store.RuleProfile(version)
	if err == nil {
		s.ruleCache.Store(version, profile)
		return profile, nil
	}
	if version == s.Store.Rules.Version {
		return s.Store.Rules, nil
	}
	return rules.RuleSet{}, err
}

// marginProfile lets a position whose rule version was never recorded use the
// current rules. A failed read is returned instead of repricing the position.
func (s *Service) marginProfile(profile rules.RuleSet, err error) (rules.RuleSet, error) {
	if errors.Is(err, storage.ErrNotFound) {
		slog.Warn("rule profile not recorded, using current rules")
		return s.Rules, nil
	}
	return profile, err
}

func New(st *storage.Store, collector *marketprovider.Client) *Service {
	s := &Service{
		Store: st, Collector: collector, Rules: st.Rules, Now: time.Now,
		Events: NewHub(), SessionTTL: 30 * 24 * time.Hour, BcryptCost: 12,
		EasyMaxQuoteAge: 7 * 24 * time.Hour, FullQuoteMaxAge: 15 * time.Minute,
	}
	st.DepositFinalize = s.finalizeDepositTx
	st.NotificationChanged = func(userID, kind string) {
		if kind == "" {
			s.PublishUser(userID, "notification.read", nil)
			return
		}
		s.PublishUser(userID, "notification", map[string]any{"kind": kind})
	}
	return s
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Hub is an in-process fan-out for SSE. Notifications are persisted and are
// not made authoritative by this stream.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Event]eventFilter
}

type eventFilter struct {
	userID    string
	allQuotes bool
	quotes    map[string]bool
	private   bool
}

type Event struct {
	Type   string         `json:"type"`
	UserID string         `json:"-"`
	Data   map[string]any `json:"data"`
	At     time.Time      `json:"at"`
}

func NewHub() *Hub { return &Hub{subs: map[chan Event]eventFilter{}} }

func (h *Hub) Subscribe() chan Event {
	return h.SubscribeFor("", nil, true, true)
}

func (h *Hub) SubscribeFor(userID string, quotes map[string]bool, allQuotes, private bool) chan Event {
	ch := make(chan Event, 64)
	h.mu.Lock()
	h.subs[ch] = eventFilter{userID: userID, quotes: quotes, allQuotes: allQuotes, private: private}
	h.mu.Unlock()
	return ch
}

func (h *Hub) SetQuotes(ch chan Event, quotes map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if filter, ok := h.subs[ch]; ok {
		filter.quotes = quotes
		h.subs[ch] = filter
	}
}

func (h *Hub) Unsubscribe(ch chan Event) {
	h.mu.Lock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *Hub) Publish(ev Event) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, filter := range h.subs {
		if ev.UserID != "" && (!filter.private || filter.userID != "" && filter.userID != ev.UserID) {
			continue
		}
		if ev.UserID == "" && !filter.allQuotes {
			id, _ := ev.Data["instrumentId"].(string)
			if ev.Type != "quote" || !filter.quotes[id] {
				continue
			}
		}
		select {
		case ch <- ev:
		default:
			if ev.UserID == "" && filter.allQuotes {
				// Legacy all-quote streams receive every public quote; the next
				// poll supersedes a skipped one, so do not force a reconnect loop.
				continue
			}
			// A reconnect invalidates client snapshots. A silent drop could
			// leave private state looking current after a missed change.
			delete(h.subs, ch)
			close(ch)
		}
	}
}

func (s *Service) PublishUser(userID, typ string, data map[string]any) {
	if s.Events != nil {
		s.Events.Publish(Event{Type: typ, UserID: userID, Data: data, At: s.now()})
	}
}

func (s *Service) PublishPublic(typ string, data map[string]any) {
	if s.Events != nil {
		s.Events.Publish(Event{Type: typ, Data: data, At: s.now()})
	}
}

// ---- Authentication ----

type RegisterInput struct {
	Email           string
	Password        string
	AccountName     string
	Mode            rules.Mode
	InitialFunds    string
	InitialCurrency money.Currency
}

type AuthResult struct {
	User    storage.User
	Session storage.Session
	Token   string
	Account storage.Account
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func ValidateRegistration(email, password string) error {
	email = strings.TrimSpace(email)
	if len(email) > 254 || !emailRe.MatchString(email) {
		return storage.Err("VALIDATION", "有効なメールアドレスを入力してください", 400)
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return storage.Err("VALIDATION", "有効なメールアドレスを入力してください", 400)
	}
	if len(password) < 10 {
		return storage.Err("VALIDATION", "パスワードは10文字以上にしてください", 400)
	}
	if len([]byte(password)) > 72 {
		return storage.Err("VALIDATION", "パスワードが長すぎます", 400)
	}
	return nil
}

func (s *Service) Register(ctx context.Context, in RegisterInput) (AuthResult, error) {
	if err := ValidateRegistration(in.Email, in.Password); err != nil {
		return AuthResult{}, err
	}
	if in.Mode == "" {
		in.Mode = rules.Easy
	}
	if !in.Mode.Valid() {
		return AuthResult{}, storage.Err("VALIDATION", "mode must be EASY or FULL", 400)
	}
	if in.InitialCurrency == "" {
		in.InitialCurrency = money.JPY
	}
	if !in.InitialCurrency.Valid() {
		return AuthResult{}, storage.Err("VALIDATION", "initial currency must be JPY or USD", 400)
	}
	funds := decimal.NewFromInt(2000000)
	if strings.TrimSpace(in.InitialFunds) != "" {
		d, err := money.ParseNumber(in.InitialFunds)
		if err != nil || d.IsNegative() {
			return AuthResult{}, storage.Err("VALIDATION", "初期資金は0以上の半角数字で入力してください", 400)
		}
		funds = d
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), s.BcryptCost)
	if err != nil {
		return AuthResult{}, err
	}
	user, err := s.Store.CreateUser(ctx, in.Email, string(hash))
	if err != nil {
		return AuthResult{}, err
	}
	accName := strings.TrimSpace(in.AccountName)
	if accName == "" {
		accName = "メイン口座"
	}
	acc, err := s.Store.CreateAccount(ctx, user.ID, accName, in.Mode, money.Money{Amount: funds, Currency: in.InitialCurrency})
	if err != nil {
		if derr := s.Store.DeleteUser(context.WithoutCancel(ctx), user.ID); derr != nil {
			// The address stays taken by a user without an account.
			slog.Error("roll back registration", "user", user.ID, "error", derr)
		}
		return AuthResult{}, err
	}
	sess, token, err := s.newSession(ctx, user.ID, "", "")
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{User: user, Session: sess, Token: token, Account: acc}, nil
}

func (s *Service) newSession(ctx context.Context, userID, ua, ip string) (storage.Session, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return storage.Session{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	expires := s.now().Add(s.SessionTTL)
	sess, err := s.Store.CreateSession(ctx, userID, hex.EncodeToString(hash[:]), expires, ua, ip)
	return sess, token, err
}

func TokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Service) Login(ctx context.Context, email, password, ua, ip string) (AuthResult, error) {
	user, err := s.Store.UserByEmail(ctx, email)
	if errors.Is(err, storage.ErrNotFound) {
		return AuthResult{}, storage.Err("INVALID_CREDENTIALS", "メールアドレスまたはパスワードが違います", 401)
	}
	if err != nil {
		return AuthResult{}, err
	}
	if user.DisabledAt != nil {
		return AuthResult{}, storage.Err("INVALID_CREDENTIALS", "メールアドレスまたはパスワードが違います", 401)
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return AuthResult{}, storage.Err("INVALID_CREDENTIALS", "メールアドレスまたはパスワードが違います", 401)
	}
	sess, token, err := s.newSession(ctx, user.ID, ua, ip)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{User: user, Session: sess, Token: token}, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (storage.User, storage.Session, error) {
	if token == "" {
		return storage.User{}, storage.Session{}, storage.Err("UNAUTHENTICATED", "ログインしてください", 401)
	}
	sess, u, err := s.Store.SessionByTokenHash(ctx, TokenHash(token))
	if errors.Is(err, storage.ErrNotFound) {
		return storage.User{}, storage.Session{}, storage.Err("UNAUTHENTICATED", "ログインの有効期限が切れました", 401)
	}
	return u, sess, err
}

func (s *Service) Logout(ctx context.Context, sessionID string) error {
	return s.Store.RevokeSessionByID(ctx, sessionID)
}

func (s *Service) ChangePassword(ctx context.Context, userID, sessionID, current, next string) error {
	if len(next) < 10 {
		return storage.Err("VALIDATION", "パスワードは10文字以上にしてください", 400)
	}
	if len([]byte(next)) > 72 {
		return storage.Err("VALIDATION", "パスワードが長すぎます", 400)
	}
	user, err := s.Store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(current)) != nil {
		return storage.Err("INVALID_CREDENTIALS", "現在のパスワードが違います", 401)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), s.BcryptCost)
	if err != nil {
		return err
	}
	if err := s.Store.UpdatePassword(ctx, userID, string(hash)); err != nil {
		return err
	}
	return s.Store.RevokeOtherSessions(ctx, userID, sessionID)
}

// ---- helpers ----

func decs(d decimal.Decimal) string { return d.String() }

func (s *Service) latestQuote(ctx context.Context, instrumentID string) (storage.Quote, error) {
	q, err := s.Store.Quote(ctx, instrumentID)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.Quote{}, storage.Err("QUOTE_UNAVAILABLE", "価格を取得できません。再試行してください。", 503)
	}
	if err == nil && q.MarketTime.After(s.now().Add(storage.MaxQuoteClockSkew)) {
		return storage.Quote{}, storage.Err("QUOTE_UNAVAILABLE", "価格時刻が不正です。価格を更新してください。", 503)
	}
	return q, err
}

func (s *Service) fxRate(ctx context.Context) (decimal.Decimal, error) {
	r, _, err := s.Store.LatestFX(ctx)
	return r, err
}

func (s *Service) instrument(ctx context.Context, id string) (storage.Instrument, error) {
	in, err := s.Store.Instrument(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.Instrument{}, storage.Err("INSTRUMENT_NOT_FOUND", "銘柄が見つかりません", 404)
	}
	return in, err
}

func validateQuantity(market rules.Market, q decimal.Decimal) error {
	if err := validatePositionQuantity(q); err != nil {
		return err
	}
	if q.Exponent() < -6 {
		return storage.Err("VALIDATION", "数量は小数6桁までです", 400)
	}
	return nil
}

// Corporate actions can create holdings finer than the order-entry precision.
// Server-derived liquidation quantities must retain those exact units.
func validatePositionQuantity(q decimal.Decimal) error {
	if !q.IsPositive() {
		return storage.Err("VALIDATION", "数量は正の数にしてください", 400)
	}
	if q.Abs().GreaterThan(storage.MaxQuantity) {
		return storage.Err("QUANTITY_LIMIT", "数量が上限を超えています", 400)
	}
	return nil
}

func fmtJPY(d decimal.Decimal) string { return d.Round(0).StringFixed(0) }
func fmtMoney(m money.Money) string   { return m.Amount.StringFixed(m.Currency.Scale()) }

// fmtAny is used only in notification text.
func fmtAny(v any) string { return fmt.Sprintf("%v", v) }
