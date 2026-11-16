package certs

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/providers/dns/route53"
	"github.com/go-acme/lego/v4/registration"
)

const (
	renewBefore   = 30 * 24 * time.Hour
	checkInterval = 12 * time.Hour
	retryInterval = 5 * time.Minute
)

type Manager struct {
	domain    string
	email     string
	staging   bool
	resolvers []string
	dir       string

	cert atomic.Pointer[tls.Certificate]
	log  *slog.Logger
}

func NewManager(domain, email string, staging bool, resolvers []string, dataDir string, log *slog.Logger) *Manager {
	sub := "acme-production"
	if staging {
		sub = "acme-staging"
	}
	return &Manager{
		domain:    domain,
		email:     email,
		staging:   staging,
		resolvers: resolvers,
		dir:       filepath.Join(dataDir, sub),
		log:       log,
	}
}

func (m *Manager) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if c := m.cert.Load(); c != nil {
		return c, nil
	}
	return nil, errors.New("certificate not available yet")
}

func (m *Manager) Ready() bool { return m.cert.Load() != nil }

func (m *Manager) Run(ctx context.Context) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		m.log.Error("cert dir", "err", err)
	}
	if err := m.loadCached(); err != nil {
		m.log.Info("no cached certificate", "reason", err.Error())
	}
	for {
		wait := checkInterval
		if m.needsIssue() {
			if err := m.obtain(ctx); err != nil {
				m.log.Error("certificate issuance failed", "err", err, "retry_in", retryInterval)
				wait = retryInterval
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (m *Manager) needsIssue() bool {
	c := m.cert.Load()
	if c == nil || c.Leaf == nil {
		return true
	}
	return time.Until(c.Leaf.NotAfter) < renewBefore
}

func (m *Manager) certPath() string { return filepath.Join(m.dir, "cert.pem") }
func (m *Manager) keyPath() string  { return filepath.Join(m.dir, "key.pem") }

func (m *Manager) loadCached() error {
	pair, err := tls.LoadX509KeyPair(m.certPath(), m.keyPath())
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	if time.Now().After(leaf.NotAfter) {
		return errors.New("cached certificate expired")
	}
	pair.Leaf = leaf
	m.cert.Store(&pair)
	m.log.Info("loaded cached certificate", "not_after", leaf.NotAfter.Format(time.RFC3339))
	return nil
}

type acmeUser struct {
	email string
	reg   *registration.Resource
	key   crypto.PrivateKey
}

func (u *acmeUser) GetEmail() string                        { return u.email }
func (u *acmeUser) GetRegistration() *registration.Resource { return u.reg }
func (u *acmeUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

func (m *Manager) account() (*acmeUser, error) {
	keyFile := filepath.Join(m.dir, "account.key")
	regFile := filepath.Join(m.dir, "account.json")

	var key *ecdsa.PrivateKey
	if b, err := os.ReadFile(keyFile); err == nil {
		blk, _ := pem.Decode(b)
		if blk == nil {
			return nil, errors.New("account.key: bad PEM")
		}
		key, err = x509.ParseECPrivateKey(blk.Bytes)
		if err != nil {
			return nil, err
		}
	} else {
		var gerr error
		key, gerr = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if gerr != nil {
			return nil, gerr
		}
		der, gerr := x509.MarshalECPrivateKey(key)
		if gerr != nil {
			return nil, gerr
		}
		pemBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
		if gerr := os.WriteFile(keyFile, pemBytes, 0o600); gerr != nil {
			return nil, gerr
		}
	}

	u := &acmeUser{email: m.email, key: key}
	if b, err := os.ReadFile(regFile); err == nil {
		var reg registration.Resource
		if err := json.Unmarshal(b, &reg); err == nil {
			u.reg = &reg
		}
	}
	return u, nil
}

func (m *Manager) obtain(ctx context.Context) error {
	user, err := m.account()
	if err != nil {
		return fmt.Errorf("acme account: %w", err)
	}

	cfg := lego.NewConfig(user)
	cfg.Certificate.KeyType = certcrypto.EC256
	if m.staging {
		cfg.CADirURL = lego.LEDirectoryStaging
	} else {
		cfg.CADirURL = lego.LEDirectoryProduction
	}
	client, err := lego.NewClient(cfg)
	if err != nil {
		return fmt.Errorf("lego client: %w", err)
	}

	provider, err := route53.NewDNSProvider()
	if err != nil {
		return fmt.Errorf("route53 provider: %w", err)
	}
	opts := []dns01.ChallengeOption{}
	if len(m.resolvers) > 0 {
		opts = append(opts, dns01.AddRecursiveNameservers(m.resolvers))
	}
	if err := client.Challenge.SetDNS01Provider(provider, opts...); err != nil {
		return fmt.Errorf("dns01 provider: %w", err)
	}

	if user.reg == nil {
		reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return fmt.Errorf("acme register: %w", err)
		}
		user.reg = reg
		if b, err := json.Marshal(reg); err == nil {
			_ = os.WriteFile(filepath.Join(m.dir, "account.json"), b, 0o600)
		}
	}

	m.log.Info("requesting certificate via DNS-01", "domain", m.domain, "staging", m.staging)
	res, err := client.Certificate.Obtain(certificate.ObtainRequest{
		Domains: []string{m.domain},
		Bundle:  true,
	})
	if err != nil {
		return fmt.Errorf("obtain: %w", err)
	}
	if err := os.WriteFile(m.keyPath(), res.PrivateKey, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(m.certPath(), res.Certificate, 0o644); err != nil {
		return err
	}
	if err := m.loadCached(); err != nil {
		return fmt.Errorf("load new certificate: %w", err)
	}
	return nil
}
