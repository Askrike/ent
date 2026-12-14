package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/server"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func splitList(raw string) []string {
	var out []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if n, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil {
		return n
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return d
	}
	return def
}

func serverCmd() *cobra.Command {
	var cfg server.Config
	var autoStop, retention, defaultQuota string
	cmd := &cobra.Command{
		Use:     "server",
		GroupID: "admin",
		Short:   "Run the ent control plane (API, dashboard, worker gateway)",
		Example: "  ent server --url https://ent.example.com --data /var/lib/bat\n  ent server --url https://ent.example.com --addr :443 --tls",
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			if cfg.AutoStopDefault, err = api.ParseServerDuration(autoStop); err != nil {
				return fmt.Errorf("--auto-stop-default: %w", err)
			}
			if cfg.AutoStopDefault > 0 && (cfg.AutoStopDefault < api.MinAutoStop || cfg.AutoStopDefault > api.MaxAutoStop) {
				return fmt.Errorf("--auto-stop-default must be between %s and %s, or 0 for never", api.FormatAutoStop(api.MinAutoStop), api.FormatAutoStop(api.MaxAutoStop))
			}
			if cfg.StoppedRetention, err = api.ParseServerDuration(retention); err != nil {
				return fmt.Errorf("--stopped-retention: %w", err)
			}
			quota, err := server.ParseQuota(defaultQuota)
			if err != nil {
				return fmt.Errorf("--default-quota: %w", err)
			}
			cfg.DefaultQuota = quota
			if cfg.WebDir != "" && cfg.WebUpstream == "" {
				cfg.WebUpstream = "http://127.0.0.1:44200"
			}
			s, err := server.New(cfg)
			if err != nil {
				return err
			}
			defer s.Close()
			if err := s.StartWeb(cmd.Context()); err != nil {
				return err
			}
			return s.Run(cmd.Context())
		},
	}
	persistent := cmd.PersistentFlags()
	persistent.StringVar(&cfg.DataDir, "data", envOr("BAT_DATA_DIR", "./bat-data"), "data directory for the database and certificates (env BAT_DATA_DIR)")
	persistent.StringVar(&cfg.SecretKeyFile, "secret-key-file", os.Getenv("BAT_SECRET_KEY_FILE"), "file holding the key that encrypts secrets in the database, kept outside --data (e.g. a Docker secret or systemd credential); defaults to secrets.key in --data (env BAT_SECRET_KEY_FILE)")
	persistent.StringVar(&cfg.BaseURL, "url", os.Getenv("BAT_PUBLIC_URL"), "public URL of this server, e.g. https://ent.example.com (env BAT_PUBLIC_URL)")
	f := cmd.Flags()
	f.StringVar(&cfg.Addr, "addr", envOr("BAT_ADDR", ":8080"), "listen address (env BAT_ADDR)")
	f.StringVar(&cfg.AdminGitHub, "admin-github", os.Getenv("BAT_ADMIN_GITHUB"), "GitHub username of the admin; only that account can claim or keep the admin role (env BAT_ADMIN_GITHUB)")
	f.StringVar(&cfg.PreviewDomain, "preview-domain", os.Getenv("BAT_PREVIEW_DOMAIN"), "domain for preview URLs like <sandbox>-<port>.<domain>; defaults to the URL's host (env BAT_PREVIEW_DOMAIN)")
	f.StringVar(&cfg.WebDir, "web-dir", os.Getenv("BAT_WEB_DIR"), "directory of the dashboard app to run with Node (env BAT_WEB_DIR)")
	f.StringVar(&cfg.WebUpstream, "web-upstream", os.Getenv("BAT_WEB_UPSTREAM"), "URL of an already running dashboard (env BAT_WEB_UPSTREAM)")
	f.StringVar(&cfg.DistDir, "dist-dir", os.Getenv("BAT_DIST_DIR"), "directory with bat and bat-agent binaries served to workers (env BAT_DIST_DIR)")
	f.BoolVar(&cfg.AutoTLS, "tls", os.Getenv("BAT_TLS") == "1" || os.Getenv("BAT_TLS") == "true", "serve HTTPS with automatic Let's Encrypt certificates for the URL host and preview hosts; listens on --addr (use :443) and :80 (env BAT_TLS)")
	f.StringVar(&cfg.ACMEEmail, "acme-email", os.Getenv("BAT_ACME_EMAIL"), "optional contact email for Let's Encrypt (env BAT_ACME_EMAIL)")
	f.StringVar(&cfg.ACMEAddr, "acme-http-addr", envOr("BAT_ACME_HTTP_ADDR", ":80"), "HTTP listener used for redirects and ACME challenges")
	f.StringSliceVar(&cfg.TrustedProxies, "trusted-proxy", splitList(os.Getenv("BAT_TRUSTED_PROXIES")), "IP or CIDR of a reverse proxy in front of the server whose X-Forwarded-For is believed; loopback is always trusted (repeatable, env BAT_TRUSTED_PROXIES)")
	f.StringVar(&cfg.Signup, "signup", envOr("BAT_SIGNUP", "invite"), "who may create an account: invite (only people the admin added) or open (anyone who signs in with GitHub) (env BAT_SIGNUP)")
	f.StringVar(&defaultQuota, "default-quota", os.Getenv("BAT_DEFAULT_QUOTA"), "quota for accounts created by open signup, e.g. cpus=4,memory=8,disk=100 (memory and disk in GB); unset means no limit (env BAT_DEFAULT_QUOTA)")
	f.StringVar(&cfg.BillingURL, "billing-url", os.Getenv("BAT_BILLING_URL"), "URL of a billing service that authorizes every sandbox start and reads usage; unset turns billing off (env BAT_BILLING_URL)")
	abuse := server.DefaultAbuseThresholds()
	f.Float64Var(&cfg.Abuse.EgressGBPerDay, "abuse-egress-gb", envFloat("BAT_ABUSE_EGRESS_GB", abuse.EgressGBPerDay), "flag a sandbox that sends more than this many GB in 24 hours; 0 turns it off (env BAT_ABUSE_EGRESS_GB)")
	f.Float64Var(&cfg.Abuse.NewAccountEgressGB, "abuse-new-account-egress-gb", envFloat("BAT_ABUSE_NEW_ACCOUNT_EGRESS_GB", abuse.NewAccountEgressGB), "flag a sandbox of a new account that sends more than this many GB in 24 hours; 0 turns it off (env BAT_ABUSE_NEW_ACCOUNT_EGRESS_GB)")
	f.DurationVar(&cfg.Abuse.NewAccountAge, "abuse-new-account-age", envDuration("BAT_ABUSE_NEW_ACCOUNT_AGE", abuse.NewAccountAge), "how long an account counts as new for --abuse-new-account-egress-gb (env BAT_ABUSE_NEW_ACCOUNT_AGE)")
	f.Float64Var(&cfg.Abuse.CPUPercent, "abuse-cpu-percent", envFloat("BAT_ABUSE_CPU_PERCENT", abuse.CPUPercent), "flag a sandbox whose vCPUs stay busier than this percentage for --abuse-cpu-for; 0 turns it off (env BAT_ABUSE_CPU_PERCENT)")
	f.DurationVar(&cfg.Abuse.CPUFor, "abuse-cpu-for", envDuration("BAT_ABUSE_CPU_FOR", abuse.CPUFor), "how long CPU must stay above --abuse-cpu-percent before a sandbox is flagged (env BAT_ABUSE_CPU_FOR)")
	f.IntVar(&cfg.Abuse.SandboxesPerHour, "abuse-sandboxes-per-hour", envInt("BAT_ABUSE_SANDBOXES_PER_HOUR", abuse.SandboxesPerHour), "flag a person who creates this many sandboxes within an hour; 0 turns it off (env BAT_ABUSE_SANDBOXES_PER_HOUR)")
	f.StringVar(&cfg.BillingSecretFile, "billing-secret-file", os.Getenv("BAT_BILLING_SECRET_FILE"), "file holding the secret (32+ bytes) shared with the billing service; required with --billing-url (env BAT_BILLING_SECRET_FILE)")
	f.IntVar(&cfg.WebhooksPerMinute, "webhook-rate", envInt("BAT_WEBHOOK_RATE", 60), "webhook calls each routine trigger accepts per minute before answering 429 (env BAT_WEBHOOK_RATE)")
	f.StringVar(&cfg.SandboxBlockPorts, "sandbox-block-ports", os.Getenv("BAT_SANDBOX_BLOCK_PORTS"), "outbound TCP ports sandboxes may not connect to, comma separated, e.g. 25,465,587 to stop mail spam; every worker drops them (env BAT_SANDBOX_BLOCK_PORTS)")
	f.StringVar(&autoStop, "auto-stop-default", envOr("BAT_AUTO_STOP_DEFAULT", "0"), "idle time after which a sandbox stops, such as 1h or 2d, unless its owner or the sandbox sets another; 0 means never (env BAT_AUTO_STOP_DEFAULT)")
	f.StringVar(&retention, "stopped-retention", envOr("BAT_STOPPED_RETENTION", "0"), "delete a sandbox that has been stopped this long, such as 336h or 14d, warning in the dashboard 3 days before; templates are kept; 0 keeps them forever (env BAT_STOPPED_RETENTION)")
	cmd.AddCommand(
		&cobra.Command{
			Use:   "setup-link",
			Short: "Print the one-time link that sets up a fresh server",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				link, err := server.SetupLink(cmd.Context(), cfg)
				if err != nil {
					return err
				}
				fmt.Println(link)
				return nil
			},
		},
		&cobra.Command{
			Use:   "join-command",
			Short: "Print a one-time command that adds a worker, without signing in",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				command, err := server.WorkerJoinCommand(cmd.Context(), cfg)
				if err != nil {
					return err
				}
				fmt.Println(command)
				return nil
			},
		},
	)
	return cmd
}
