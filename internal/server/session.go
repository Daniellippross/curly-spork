package server

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/daniellippross/curly-spork/internal/auth"
	"github.com/daniellippross/curly-spork/internal/store"
)

var (
	errLoggedOut = errors.New("log in first")
	errBadLogin  = errors.New("wrong email address or password")
	errTooMany   = errors.New("too many attempts. Wait a few minutes and try again")
)

const (
	cookieName = "curly_spork_session"

	// Attempts allowed per limiter window.
	loginsPerAccount = 10  // for one email address from one network address
	triesPerAddress  = 100 // logins and sign-ups from one network address
)

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type accountInfo struct {
	Email string `json:"email"`
}

func (s *server) signUp(w http.ResponseWriter, r *http.Request) error {
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		return err
	}
	email, err := auth.NormalizeEmail(c.Email)
	if err != nil {
		return err
	}
	if err := auth.CheckPassword(c.Password); err != nil {
		return err
	}
	if !s.attempts.take(clientNetwork(r), triesPerAddress) {
		return errTooMany
	}
	account, err := s.store.CreateAccount(r.Context(), email, auth.Hash(c.Password))
	if err != nil {
		return err
	}
	return s.startSession(w, r, account, http.StatusCreated)
}

func (s *server) logIn(w http.ResponseWriter, r *http.Request) error {
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		return err
	}
	email, err := auth.NormalizeEmail(c.Email)
	if err != nil {
		return err
	}
	network := clientNetwork(r)
	if !s.attempts.take(network, triesPerAddress) || !s.attempts.take(network+" "+email, loginsPerAccount) {
		return errTooMany
	}
	account, hash, err := s.store.AccountByEmail(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) {
		hash = s.decoy
	} else if err != nil {
		return err
	}
	if !auth.Verify(c.Password, hash) || account == nil {
		return errBadLogin
	}
	s.attempts.forget(network + " " + email)
	return s.startSession(w, r, account, http.StatusOK)
}

func (s *server) logOut(w http.ResponseWriter, r *http.Request) error {
	if cookie, err := r.Cookie(cookieName); err == nil {
		if err := s.store.EndSession(r.Context(), cookie.Value); err != nil {
			return err
		}
	}
	setCookie(w, r, "", time.Unix(1, 0))
	return noContent(w, nil)
}

func (s *server) whoAmI(w http.ResponseWriter, r *http.Request, a *store.Account) error {
	return writeJSON(w, http.StatusOK, accountInfo{a.Email})
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, a *store.Account, status int) error {
	token, expires, err := a.StartSession(r.Context())
	if err != nil {
		return err
	}
	setCookie(w, r, token, expires)
	return writeJSON(w, status, accountInfo{a.Email})
}

// account returns the account whose session the request carries.
func (s *server) account(w http.ResponseWriter, r *http.Request) (*store.Account, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return nil, errLoggedOut
	}
	account, renewed, err := s.store.Session(r.Context(), cookie.Value)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errLoggedOut
	}
	if err != nil {
		return nil, err
	}
	if !renewed.IsZero() {
		setCookie(w, r, cookie.Value, renewed)
	}
	return account, nil
}

func setCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, // out of reach of scripts
		SameSite: http.SameSiteLaxMode,
		// Browsers refuse Secure cookies over plain HTTP, which is how the app
		// runs at home. The header is what proxies that add HTTPS send.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

// clientNetwork identifies where a request comes from for limiting attempts.
// One IPv6 customer has a whole /64 to choose addresses from, so it counts as
// one.
func clientNetwork(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if prefix, err := addr.Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return addr.String()
}

// limiter counts attempts per key in windows of a fixed length. The counts are
// in memory: restarting the app clears them.
type limiter struct {
	window time.Duration
	now    func() time.Time

	mu     sync.Mutex
	counts map[string]int
	resets time.Time
}

func newLimiter(window time.Duration) *limiter {
	return &limiter{window: window, now: time.Now, counts: map[string]int{}}
}

// take records an attempt and reports whether it is within the limit.
func (l *limiter) take(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := l.now(); !now.Before(l.resets) {
		clear(l.counts)
		l.resets = now.Add(l.window)
	}
	if l.counts[key] >= limit {
		return false
	}
	l.counts[key]++
	return true
}

func (l *limiter) forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.counts, key)
}
