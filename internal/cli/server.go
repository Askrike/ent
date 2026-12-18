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

func envBool(key string, def bool) bool {
	if b, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return b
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
	var autoStop, retention, defaultQuota, sizes, tcpPorts string
	var customSizes bool
	cmd := &cobra.Command{
		Use:     "server",
		GroupID: "admin",
		Short:   "Run the ent control plane (API, dashboard, worker gateway)",
		Example: "  ent server --url https://ent.example.com --data /var/lib/ent\n  ent server --url https://ent.example.com --addr :443 --tls",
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
			if strings.TrimSpace(sizes) != "" {
				if cfg.Sizes, err = api.ParseSizes(sizes); err != nil {
					return fmt.Errorf("--sizes: %w", err)
				}
			}
			cfg.NoCustomSizes = !customSizes
			if cfg.TCPPorts, err = server.ParseTCPPorts(tcpPorts); err != nil {
				return fmt.Errorf("--tcp-ports: %w", err)
			}
			if cfg.WebDir != "" && cfg.WebUpstream == "" {
				cfg.WebUpstream = "http://127.0.0.1:44200"
			}
			cfg.Extensions = serverExtensions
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
	persistent.StringVar(&cfg.DataDir, "data", envOr("ENT_DATA_DIR", "./ent-data"), "data directory for the database and certificates (env ENT_DATA_DIR)")
	persistent.StringVar(&cfg.SecretKeyFile, "secret-key-file", os.Getenv("ENT_SECRET_KEY_FILE"), "file holding the key that encrypts secrets in the database, kept outside --data (e.g. a Docker secret or systemd credential); defaults to secrets.key in --data (env ENT_SECRET_KEY_FILE)")
	persistent.StringVar(&cfg.BaseURL, "url", os.Getenv("ENT_PUBLIC_URL"), "public URL of this server, e.g. https://ent.example.com (env ENT_PUBLIC_URL)")
	f := cmd.Flags()
	f.StringVar(&cfg.Addr, "addr", envOr("ENT_ADDR", ":8080"), "listen address (env ENT_ADDR)")
	f.StringVar(&cfg.AdminGitHub, "admin-github", os.Getenv("ENT_ADMIN_GITHUB"), "GitHub username of the admin; only that account can claim or keep the admin role (env ENT_ADMIN_GITHUB)")
	f.StringVar(&cfg.PreviewDomain, "preview-domain", os.Getenv("ENT_PREVIEW_DOMAIN"), "domain for preview URLs like <sandbox>-<port>.<domain>; defaults to the URL's host (env ENT_PREVIEW_DOMAIN)")
	f.StringVar(&tcpPorts, "tcp-ports", os.Getenv("ENT_TCP_PORTS"), "public TCP ports the control plane listens on and hands to shared sandbox ports, for game servers, databases and other non-HTTP services, e.g. 25565-25600; unset means none (env ENT_TCP_PORTS)")
	f.StringVar(&cfg.TCPHost, "tcp-host", os.Getenv("ENT_TCP_HOST"), "host name shown in public TCP addresses; defaults to the URL's host (env ENT_TCP_HOST)")
	f.StringVar(&cfg.WebDir, "web-dir", os.Getenv("ENT_WEB_DIR"), "directory of the dashboard app to run with Node (env ENT_WEB_DIR)")
	f.StringVar(&cfg.WebUpstream, "web-upstream", os.Getenv("ENT_WEB_UPSTREAM"), "URL of an already running dashboard (env ENT_WEB_UPSTREAM)")
	f.StringVar(&cfg.UpdateChannel, "update-channel", envOr("ENT_UPDATE_CHANNEL", "stable"), "release channel to tell admins about new builds of: stable, edge or off; a timer from ent server update --install-timer sets its own (env ENT_UPDATE_CHANNEL)")
	f.StringVar(&cfg.UpdateFrom, "update-from", os.Getenv("ENT_UPDATE_FROM"), "base URL of the build to check instead of the GitHub release, such as a mirror (env ENT_UPDATE_FROM)")
	cfg.UpdatePublicKey = os.Getenv(updatePublicKeyEnv)
	f.StringVar(&cfg.DistDir, "dist-dir", os.Getenv("ENT_DIST_DIR"), "directory with ent and ent-agent binaries served to workers (env ENT_DIST_DIR)")
	f.BoolVar(&cfg.AutoTLS, "tls", os.Getenv("ENT_TLS") == "1" || os.Getenv("ENT_TLS") == "true", "serve HTTPS with automatic Let's Encrypt certificates for the URL host and preview hosts; listens on --addr (use :443) and :80 (env ENT_TLS)")
	f.StringVar(&cfg.ACMEEmail, "acme-email", os.Getenv("ENT_ACME_EMAIL"), "optional contact email for Let's Encrypt (env ENT_ACME_EMAIL)")
	f.StringVar(&cfg.ACMEAddr, "acme-http-addr", envOr("ENT_ACME_HTTP_ADDR", ":80"), "HTTP listener used for redirects and ACME challenges")
	f.StringSliceVar(&cfg.TrustedProxies, "trusted-proxy", splitList(os.Getenv("ENT_TRUSTED_PROXIES")), "IP or CIDR of a reverse proxy in front of the server whose X-Forwarded-For is believed; loopback is always trusted (repeatable, env ENT_TRUSTED_PROXIES)")
	f.StringVar(&cfg.Signup, "signup", envOr("ENT_SIGNUP", "invite"), "who may create an account: invite (only people the admin added) or open (anyone who signs in with GitHub) (env ENT_SIGNUP)")
	f.StringVar(&cfg.DefaultSize, "default-size", os.Getenv("ENT_DEFAULT_SIZE"), "size of a new sandbox when the request names none; defaults to "+api.DefaultSize+", or the first of --sizes when that has no "+api.DefaultSize+" (env ENT_DEFAULT_SIZE)")
	f.StringVar(&sizes, "sizes", os.Getenv("ENT_SIZES"), "the sizes this server offers, in order, as name=vCPUs/memory GB/disk GB, e.g. small=2/4/51,medium=4/8/51,large=8/16/111; unset means "+api.SizeChoices()+" (env ENT_SIZES)")
	f.BoolVar(&customSizes, "custom-sizes", envBool("ENT_CUSTOM_SIZES", true), "let people pick their own vCPUs, memory and disk; false allows only the sizes in --sizes, while existing custom sandboxes keep their size (env ENT_CUSTOM_SIZES)")
	f.StringVar(&defaultQuota, "default-quota", os.Getenv("ENT_DEFAULT_QUOTA"), "quota for accounts created by open signup, and the starting quota when an admin adds someone, e.g. cpus=4,memory=8,disk=100 (memory and disk in GB); unset means no limit for open signup and 8 vCPU, 16 GB, 200 GB for people an admin adds (env ENT_DEFAULT_QUOTA)")
	abuse := server.DefaultAbuseThresholds()
	f.Float64Var(&cfg.Abuse.EgressGBPerDay, "abuse-egress-gb", envFloat("ENT_ABUSE_EGRESS_GB", abuse.EgressGBPerDay), "flag a sandbox that sends more than this many GB in 24 hours; 0 turns it off (env ENT_ABUSE_EGRESS_GB)")
	f.Float64Var(&cfg.Abuse.NewAccountEgressGB, "abuse-new-account-egress-gb", envFloat("ENT_ABUSE_NEW_ACCOUNT_EGRESS_GB", abuse.NewAccountEgressGB), "flag a sandbox of a new account that sends more than this many GB in 24 hours; 0 turns it off (env ENT_ABUSE_NEW_ACCOUNT_EGRESS_GB)")
	f.DurationVar(&cfg.Abuse.NewAccountAge, "abuse-new-account-age", envDuration("ENT_ABUSE_NEW_ACCOUNT_AGE", abuse.NewAccountAge), "how long an account counts as new for --abuse-new-account-egress-gb (env ENT_ABUSE_NEW_ACCOUNT_AGE)")
	f.Float64Var(&cfg.Abuse.CPUPercent, "abuse-cpu-percent", envFloat("ENT_ABUSE_CPU_PERCENT", abuse.CPUPercent), "flag a sandbox whose vCPUs stay busier than this percentage for --abuse-cpu-for; 0 turns it off (env ENT_ABUSE_CPU_PERCENT)")
	f.DurationVar(&cfg.Abuse.CPUFor, "abuse-cpu-for", envDuration("ENT_ABUSE_CPU_FOR", abuse.CPUFor), "how long CPU must stay above --abuse-cpu-percent before a sandbox is flagged (env ENT_ABUSE_CPU_FOR)")
	f.IntVar(&cfg.Abuse.SandboxesPerHour, "abuse-sandboxes-per-hour", envInt("ENT_ABUSE_SANDBOXES_PER_HOUR", abuse.SandboxesPerHour), "flag a person who creates this many sandboxes within an hour; 0 turns it off (env ENT_ABUSE_SANDBOXES_PER_HOUR)")
	f.IntVar(&cfg.WebhooksPerMinute, "webhook-rate", envInt("ENT_WEBHOOK_RATE", 60), "webhook calls each routine trigger accepts per minute before answering 429 (env ENT_WEBHOOK_RATE)")
	f.StringVar(&cfg.SandboxBlockPorts, "sandbox-block-ports", os.Getenv("ENT_SANDBOX_BLOCK_PORTS"), "outbound TCP ports sandboxes may not connect to, comma separated, e.g. 25,465,587 to stop mail spam; every worker drops them (env ENT_SANDBOX_BLOCK_PORTS)")
	f.StringVar(&autoStop, "auto-stop-default", envOr("ENT_AUTO_STOP_DEFAULT", "0"), "idle time after which a sandbox stops, such as 1h or 2d, unless its owner or the sandbox sets another; 0 means never (env ENT_AUTO_STOP_DEFAULT)")
	f.StringVar(&retention, "stopped-retention", envOr("ENT_STOPPED_RETENTION", "0"), "delete a sandbox that has been stopped this long, such as 336h or 14d, warning in the dashboard 3 days before; templates are kept; 0 keeps them forever (env ENT_STOPPED_RETENTION)")
	cmd.AddCommand(
		serverUpdateCmd(),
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
