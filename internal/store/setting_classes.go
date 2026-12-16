package store

import "strings"

type SettingClass int

const (
	SettingUnclassified SettingClass = iota
	SettingSecret
	SettingPlain
)

var settingClasses = map[string]SettingClass{
	"secret":            SettingSecret,
	"github":            SettingSecret,
	"github-last-event": SettingPlain,
	"server-update":     SettingPlain,
	"password":          SettingSecret,
	"push_vapid":        SettingSecret,
	"claude":            SettingSecret,
	"claude_accounts":   SettingSecret,
	"github_pat":        SettingSecret,
	"github_user":       SettingSecret,
	"logins":            SettingSecret,
	"apps.org":          SettingSecret,
	"apps.connections":  SettingSecret,
	"slack.org":         SettingSecret,
	"apps.pending":      SettingSecret,
	"slack.pending":     SettingSecret,
	"secrets.requests":  SettingSecret,

	schemaVersionKey:          SettingPlain,
	"admin_pin_applied":       SettingPlain,
	"sandbox-previous-name:":  SettingPlain,
	"git":                     SettingPlain,
	"browser":                 SettingPlain,
	"desktop":                 SettingPlain,
	"sessionModel":            SettingPlain,
	"sandbox_access":          SettingPlain,
	"ai_search":               SettingPlain,
	"auto_stop":               SettingPlain,
	"signup":                  SettingPlain,
	"stopped_retention_since": SettingPlain,
	UsageExportFloorKey:       SettingPlain,
	"slack.links":             SettingPlain,
	"apps.requests":           SettingPlain,
	"slack.thread:":           SettingPlain,
	"slack.reply:":            SettingPlain,
	"external_user:":          SettingPlain,
}

var secretLookingWords = []string{"token", "secret", "key", "password", "passwd", "pem", "credential", "private", "auth"}

func SettingName(key string) string {
	if rest, ok := strings.CutPrefix(key, "user/"); ok {
		if _, name, found := strings.Cut(rest, "/"); found {
			key = name
		}
	}
	if i := strings.IndexByte(key, ':'); i >= 0 {
		key = key[:i+1]
	}
	return key
}

func SettingClassOf(key string) SettingClass {
	return settingClasses[SettingName(key)]
}

func LooksSecret(key string) bool {
	name := strings.ToLower(SettingName(key))
	for _, word := range secretLookingWords {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}
