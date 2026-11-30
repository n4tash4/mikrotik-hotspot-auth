package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Domain  string
	BaseURL string

	HTTPSAddr   string
	HTTPAddr    string
	TLSDisabled bool

	DataDir string

	LEEmail       string
	Staging       bool
	ACMEResolvers []string

	RouterURL      string
	RouterUser     string
	RouterPassword string

	UMGroup       string
	UMProfile     string
	UMSharedUsers int

	HotspotLoginURL string
	LoginMethod     LoginMethod

	HAWebhookURL string

	MaxNewUsersPerHour int

	// Secret used to derive each approved account's stable hotspot password.
	PasswordKey string
	// Register an approved guest's device MAC for MAC login (default on).
	RememberDevices bool

	GoogleClientID     string
	GoogleClientSecret string
}

func Load() (*Config, error) {
	c := &Config{
		Domain:             env("DOMAIN", ""),
		HTTPSAddr:          env("HTTPS_ADDR", ":443"),
		HTTPAddr:           env("HTTP_ADDR", ":80"),
		TLSDisabled:        envBool("TLS_DISABLED", false),
		DataDir:            env("DATA_DIR", "/data"),
		LEEmail:            env("LE_EMAIL", ""),
		Staging:            envBool("STAGING", false),
		ACMEResolvers:      splitList(env("ACME_DNS_RESOLVERS", "1.1.1.1:53,8.8.8.8:53")),
		RouterURL:          strings.TrimRight(env("ROUTER_URL", ""), "/"),
		RouterUser:         env("ROUTER_USER", ""),
		RouterPassword:     env("ROUTER_PASSWORD", ""),
		UMGroup:            env("UM_GROUP", "guests"),
		UMProfile:          env("UM_PROFILE", "guest-basic"),
		UMSharedUsers:      envInt("UM_SHARED_USERS", 2),
		HotspotLoginURL:    env("HOTSPOT_LOGIN_URL", "http://login.guest.lan/login"),
		LoginMethod:        LoginMethod(strings.ToLower(env("LOGIN_METHOD", "get"))),
		HAWebhookURL:       env("HA_WEBHOOK_URL", ""),
		MaxNewUsersPerHour: envInt("MAX_NEW_USERS_PER_HOUR", 30),
		PasswordKey:        env("HOTSPOT_PASSWORD_KEY", ""),
		RememberDevices:    envBool("REMEMBER_DEVICES", true),
		GoogleClientID:     env("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret: env("GOOGLE_CLIENT_SECRET", ""),
	}

	var problems []string
	need := func(name, val string) {
		if val == "" {
			problems = append(problems, name+" is required")
		}
	}
	need("DOMAIN", c.Domain)
	need("ROUTER_URL", c.RouterURL)
	need("ROUTER_USER", c.RouterUser)
	need("ROUTER_PASSWORD", c.RouterPassword)
	need("GOOGLE_CLIENT_ID", c.GoogleClientID)
	need("GOOGLE_CLIENT_SECRET", c.GoogleClientSecret)
	need("HOTSPOT_PASSWORD_KEY", c.PasswordKey)
	if !c.TLSDisabled {
		need("LE_EMAIL", c.LEEmail)
		need("AWS_ACCESS_KEY_ID", os.Getenv("AWS_ACCESS_KEY_ID"))
		need("AWS_SECRET_ACCESS_KEY", os.Getenv("AWS_SECRET_ACCESS_KEY"))
		if os.Getenv("AWS_REGION") == "" && os.Getenv("AWS_DEFAULT_REGION") == "" {
			problems = append(problems, "AWS_REGION or AWS_DEFAULT_REGION is required")
		}
	}
	if c.LoginMethod != LoginGet && c.LoginMethod != LoginPost {
		problems = append(problems, `LOGIN_METHOD must be "get" or "post"`)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid configuration: %s", strings.Join(problems, "; "))
	}

	c.BaseURL = env("BASE_URL", "https://"+c.Domain)
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	return c, nil
}

type LoginMethod string

const (
	LoginGet  LoginMethod = "get"
	LoginPost LoginMethod = "post"
)

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "y":
		return true
	case "0", "false", "no", "n":
		return false
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
