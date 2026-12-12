package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"mikrotik-hotspot-auth/internal/config"
	"mikrotik-hotspot-auth/internal/idp"
	"mikrotik-hotspot-auth/internal/notify"
	"mikrotik-hotspot-auth/internal/um"
)

//go:embed templates/*.html
var templateFS embed.FS

const (
	flowCookie     = "hsa_flow"
	notifyCooldown = 24 * time.Hour
)

var macRE = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)

type Server struct {
	cfg       *config.Config
	providers map[string]*idp.Provider
	order     []string
	um        *um.Client
	ha        *notify.HA
	log       *slog.Logger

	states *stateStore
	waits  *stateStore // signed-in guests waiting for approval, keyed by an opaque token
	tmpl   *template.Template

	mu         sync.Mutex
	lastNotify map[string]time.Time
	created    []time.Time
}

func New(cfg *config.Config, providers []*idp.Provider, umc *um.Client, ha *notify.HA, log *slog.Logger) (*Server, error) {
	t, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:        cfg,
		providers:  make(map[string]*idp.Provider),
		um:         umc,
		ha:         ha,
		log:        log,
		states:     newStateStore(10 * time.Minute),
		waits:      newStateStore(2 * time.Hour),
		tmpl:       t,
		lastNotify: make(map[string]time.Time),
	}
	for _, p := range providers {
		s.providers[p.Name] = p
		s.order = append(s.order, p.Name)
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /start", s.handleStart)
	mux.HandleFunc("GET /callback", s.handleCallback)
	mux.HandleFunc("GET /status", s.handleStatus)
	mux.HandleFunc("GET /continue", s.handleContinue)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		s.page(w, http.StatusOK, pageData{Title: "Guest Wi-Fi", Heading: "Guest Wi-Fi",
			Message: "Join the guest network and open any web page to sign in."})
	})
	return secureHeaders(mux)
}

func (s *Server) Sweep() {
	s.states.sweep()
	s.waits.sweep()
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("provider")
	if name == "" && len(s.order) > 0 {
		name = s.order[0]
	}
	p, ok := s.providers[name]
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown sign-in method.", nil)
		return
	}

	state, err1 := randToken(32)
	nonce, err2 := randToken(16)
	if err1 != nil || err2 != nil {
		s.fail(w, http.StatusInternalServerError, "Something went wrong. Please try again.", fmt.Errorf("rand: %v %v", err1, err2))
		return
	}
	verifier := pkceVerifier()

	authURL, err := p.AuthURL(r.Context(), state, nonce, verifier)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not reach the sign-in provider. Please try again.", err)
		return
	}

	s.states.put(state, &flow{
		Provider: p.Name,
		Verifier: verifier,
		Nonce:    nonce,
		Orig:     safeURL(q.Get("orig")),
		MAC:      safeMAC(q.Get("mac")),
		IP:       safeIP(q.Get("ip")),
	})

	http.SetCookie(w, &http.Cookie{
		Name:     flowCookie,
		Value:    state,
		Path:     "/",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.cfg.BaseURL, "https://"),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		s.log.Info("provider returned error", "error", e)
		s.page(w, http.StatusOK, pageData{Title: "Sign-in cancelled", Heading: "Sign-in cancelled",
			Message: "You didn't finish signing in. Go back to the Wi-Fi sign-in page to try again."})
		return
	}

	state := q.Get("state")
	c, err := r.Cookie(flowCookie)
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) != 1 {
		s.fail(w, http.StatusBadRequest, "That sign-in link has expired. Go back to the Wi-Fi sign-in page and try again.", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: "", Path: "/", MaxAge: -1})

	f := s.states.take(state)
	if f == nil {
		s.fail(w, http.StatusBadRequest, "That sign-in link has expired. Go back to the Wi-Fi sign-in page and try again.", nil)
		return
	}
	p, ok := s.providers[f.Provider]
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown sign-in method.", nil)
		return
	}

	id, err := p.Exchange(r.Context(), q.Get("code"), f.Verifier, f.Nonce)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Sign-in failed. Please try again.", err)
		return
	}
	email := strings.ToLower(strings.TrimSpace(id.Email))
	if email == "" || !id.EmailVerified || len(email) > 254 || !strings.Contains(email, "@") {
		s.fail(w, http.StatusForbidden, "We need a verified email address from your account to continue.", nil)
		return
	}
	display := cleanText(id.Name, 64)

	s.decide(w, r, f, id, email, display)
}

type guestState int

const (
	guestNew guestState = iota
	guestPending
	guestApproved
)

var errTooManySignups = errors.New("too many new sign-ups")

func (s *Server) resolveGuest(ctx context.Context, id *idp.Identity, f *flow, email, display string) (*um.User, guestState, error) {
	u, err := s.um.Find(ctx, email)
	if err != nil {
		return nil, 0, err
	}
	state := guestPending
	if u == nil {
		if !s.allowNewAccount() {
			return nil, 0, errTooManySignups
		}
		comment := fmt.Sprintf("%s: %s (first seen %s", id.Provider, display, time.Now().Format("2006-01-02 15:04"))
		if f.MAC != "" {
			comment += ", mac " + f.MAC
		}
		comment += ")"
		if u, err = s.um.Create(ctx, email, s.cfg.UMGroup, s.cfg.UMSharedUsers, comment); err != nil {
			return nil, 0, err
		}
		s.log.Info("new guest pending approval", "email", email, "provider", id.Provider)
		state = guestNew
	} else if !u.Disabled {
		state = guestApproved
	}
	if err := s.um.EnsureProfile(ctx, email, s.cfg.UMProfile); err != nil {
		return nil, 0, err
	}
	return u, state, nil
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request, f *flow, id *idp.Identity, email, display string) {
	ctx := r.Context()
	u, state, err := s.resolveGuest(ctx, id, f, email, display)
	if errors.Is(err, errTooManySignups) {
		s.fail(w, http.StatusServiceUnavailable, "Too many new sign-ups right now. Please try again later.", nil)
		return
	}
	if err != nil {
		s.fail(w, http.StatusBadGateway, "The network is having trouble right now. Please try again shortly.", err)
		return
	}

	switch state {
	case guestNew, guestPending:
		s.notifyPending(ctx, id, email, display, f, state == guestNew)
		token, err := randToken(32)
		if err != nil {
			s.fail(w, http.StatusInternalServerError, "Something went wrong. Please try again.", err)
			return
		}
		f.Email = email
		s.waits.put(token, f)
		s.renderWaiting(w, token, email)
	case guestApproved:
		s.loginApproved(w, r, u, email, f)
	}
}

// loginApproved gives an approved guest their hotspot session.
func (s *Server) loginApproved(w http.ResponseWriter, r *http.Request, u *um.User, email string, f *flow) {
	ctx := r.Context()
	// Same password every time, so hotspot cookies on the guest's other
	// devices stay valid (the hotspot re-checks them against User Manager).
	pw := accountPassword(s.cfg.PasswordKey, email)
	if err := s.um.SetPassword(ctx, u.ID, pw); err != nil {
		s.fail(w, http.StatusBadGateway, "The network is having trouble right now. Please try again shortly.", err)
		return
	}
	if s.cfg.RememberDevices && f.MAC != "" {
		s.rememberDevice(ctx, f.MAC, email)
	}
	s.log.Info("guest approved, logging into hotspot", "email", email, "mac", f.MAC)
	s.hotspotLogin(w, r, email, pw, f.Orig)
}

func (s *Server) renderWaiting(w http.ResponseWriter, token, email string) {
	s.render(w, http.StatusOK, "waiting.html", struct{ Token, Email string }{token, email})
}

// approval reports whether the waiting guest's account is enabled.
func (s *Server) approval(ctx context.Context, f *flow) (*um.User, bool, error) {
	u, err := s.um.Find(ctx, f.Email)
	if err != nil {
		return nil, false, err
	}
	return u, u != nil && !u.Disabled, nil
}

// handleStatus is polled by the waiting page: {"state":"pending"|"approved"|"expired"}.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	f := s.waits.get(r.URL.Query().Get("t"))
	if f == nil {
		_, _ = w.Write([]byte(`{"state":"expired"}` + "\n"))
		return
	}
	_, ok, err := s.approval(r.Context(), f)
	if err != nil {
		s.log.Error("status check failed", "email", f.Email, "err", err)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"state":"error"}` + "\n"))
		return
	}
	if ok {
		_, _ = w.Write([]byte(`{"state":"approved"}` + "\n"))
		return
	}
	_, _ = w.Write([]byte(`{"state":"pending"}` + "\n"))
}

// handleContinue logs a guest in once they've been approved.
func (s *Server) handleContinue(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("t")
	f := s.waits.get(token)
	if f == nil {
		s.page(w, http.StatusOK, pageData{Title: "Sign in again", Heading: "Sign in again",
			Message: "This page has expired. Open any web page to get back to the Wi-Fi sign-in."})
		return
	}
	u, ok, err := s.approval(r.Context(), f)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "The network is having trouble right now. Please try again shortly.", err)
		return
	}
	if !ok {
		s.renderWaiting(w, token, f.Email)
		return
	}
	s.waits.take(token)
	s.loginApproved(w, r, u, f.Email, f)
}

// rememberDevice registers the device for MAC login. Failure is logged, not
// shown: the guest still gets online, they just see the portal next time.
func (s *Server) rememberDevice(ctx context.Context, mac, owner string) {
	profile, err := s.um.Profile(ctx, owner)
	if err == nil && profile == "" {
		profile = s.cfg.UMProfile
	}
	if err == nil {
		err = s.um.EnsureDevice(ctx, mac, owner, s.cfg.UMGroup, profile)
	}
	if err != nil {
		s.log.Warn("could not remember device", "mac", mac, "owner", owner, "err", err)
	}
}

// accountPassword derives a stable per-account hotspot password from a secret
// key, so the service needs no storage to reuse it.
func accountPassword(key, email string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("hotspot-account:" + email))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))[:32]
}

func (s *Server) hotspotLogin(w http.ResponseWriter, r *http.Request, user, pass, orig string) {
	if s.cfg.LoginMethod == config.LoginPost {
		s.hotspotLoginPost(w, user, pass, orig)
		return
	}
	s.hotspotLoginGet(w, r, user, pass, orig)
}
func (s *Server) hotspotLoginPost(w http.ResponseWriter, user, pass, orig string) {
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, http.StatusOK, "autologin.html", struct {
		Action, User, Pass, Dst string
	}{s.cfg.HotspotLoginURL, user, pass, orig})
}
func (s *Server) hotspotLoginGet(w http.ResponseWriter, r *http.Request, user, pass, orig string) {
	// Redirect instead of posting a form. A form on an HTTPS page that posts to
	// the HTTP hotspot triggers the browser's "insecure form" warning.
	v := url.Values{"username": {user}, "password": {pass}, "popup": {"true"}}
	if orig != "" {
		v.Set("dst", orig)
	}
	target := s.cfg.HotspotLoginURL + "?" + v.Encode()
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) notifyPending(ctx context.Context, id *idp.Identity, email, display string, f *flow, isNew bool) {
	if !s.ha.Enabled() {
		return
	}
	s.mu.Lock()
	last, seen := s.lastNotify[email]
	if !isNew && seen && time.Since(last) < notifyCooldown {
		s.mu.Unlock()
		return
	}
	s.lastNotify[email] = time.Now()
	s.mu.Unlock()

	err := s.ha.GuestPending(ctx, notify.Guest{
		Provider: id.Provider, Email: email, Name: display, MAC: f.MAC, IP: f.IP, New: isNew,
	})
	if err != nil {
		s.log.Warn("home assistant notification failed", "err", err)
	}
}

func (s *Server) allowNewAccount() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-time.Hour)
	kept := s.created[:0]
	for _, t := range s.created {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.created = kept
	if len(s.created) >= s.cfg.MaxNewUsersPerHour {
		return false
	}
	s.created = append(s.created, time.Now())
	return true
}

type pageData struct {
	Title, Heading, Message, Email string
}

func (s *Server) page(w http.ResponseWriter, status int, d pageData) {
	s.render(w, status, "page.html", d)
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		s.log.Error("render", "template", name, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, status int, msg string, cause error) {
	if cause != nil {
		s.log.Error("request failed", "msg", msg, "err", cause)
	}
	s.page(w, status, pageData{Title: "Something went wrong", Heading: "Something went wrong", Message: msg})
}

func pkceVerifier() string {
	v, err := randToken(32)
	if err != nil {
		panic(err)
	}
	return v
}

func safeURL(raw string) string {
	if raw == "" || len(raw) > 2048 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func safeMAC(s string) string {
	if macRE.MatchString(s) {
		return strings.ToUpper(s)
	}
	return ""
}

func safeIP(s string) string {
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return ""
}

func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}
