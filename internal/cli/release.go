package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/serverupdate"
	"github.com/Askrike/ent/internal/version"
)

const signingKeyEnv = "ENT_RELEASE_SIGNING_KEY"

func signingKeyFromEnv() (string, error) {
	raw := os.Getenv(signingKeyEnv)
	if raw == "" {
		return "", fmt.Errorf("%s is not set", signingKeyEnv)
	}
	return raw, nil
}

func signReleaseFiles(rawKey, embeddedPublicKey string, files []string) error {
	priv, err := release.ParsePrivateKey(rawKey)
	if err != nil {
		return err
	}
	if !release.ValidVersion(version.Version) {
		return fmt.Errorf("release binaries must be built with a version like v1.2.3 to be signed, not %q", version.Version)
	}
	if embeddedPublicKey != "" && release.PublicKeyOf(priv) != embeddedPublicKey {
		return errors.New("the signing key does not match the release public key this binary was built with")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file+release.SignatureSuffix, release.Sign(priv, filepath.Base(file), version.Version, data), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func releaseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "release",
		Short:  "Sign and check ent release binaries",
		Hidden: true,
	}
	keygen := &cobra.Command{
		Use:   "keygen",
		Short: "Print a new release signing key and its public key",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			priv, pub, err := release.GenerateKey()
			if err != nil {
				return err
			}
			fmt.Printf("%s=%s\nRELEASE_PUBLIC_KEY=%s\n", signingKeyEnv, priv, pub)
			return nil
		},
	}
	publicKey := &cobra.Command{
		Use:   "public-key",
		Short: "Print the public key of the signing key in " + signingKeyEnv,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := signingKeyFromEnv()
			if err != nil {
				return err
			}
			priv, err := release.ParsePrivateKey(raw)
			if err != nil {
				return err
			}
			fmt.Println(release.PublicKeyOf(priv))
			return nil
		},
	}
	sign := &cobra.Command{
		Use:   "sign <file>...",
		Short: "Write <file>.sig next to each file, signed with the key in " + signingKeyEnv,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := signingKeyFromEnv()
			if err != nil {
				return err
			}
			return signReleaseFiles(raw, release.PublicKey, args)
		},
	}
	var publicKeyFlag string
	verify := &cobra.Command{
		Use:   "verify <file>...",
		Short: "Check each file against its .sig with the release public key",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := publicKeyFlag
			if key == "" {
				key = release.PublicKey
			}
			if key == "" {
				return errors.New("this build has no release public key; pass --public-key")
			}
			for _, file := range args {
				data, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				sig, err := os.ReadFile(file + release.SignatureSuffix)
				if err != nil {
					return err
				}
				signed, err := release.VerifyWith(key, filepath.Base(file), data, sig)
				if err != nil {
					return err
				}
				fmt.Printf("%s: good signature for version %s\n", file, signed)
			}
			return nil
		},
	}
	verify.Flags().StringVar(&publicKeyFlag, "public-key", "", "release public key (default: the one built into this binary)")
	var commit, webArchive, out string
	var commitTime int64
	manifest := &cobra.Command{
		Use:   "manifest <dist-file>...",
		Short: "Write the manifest that ent server update reads, listing each file's checksum",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := serverupdate.Build(version.Version, commit, commitTime, args, webArchive)
			if err != nil {
				return err
			}
			b, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
			return os.WriteFile(out, append(b, '\n'), 0o644)
		},
	}
	manifest.Flags().StringVar(&commit, "commit", "", "git commit the build is from")
	manifest.Flags().Int64Var(&commitTime, "commit-time", 0, "commit time in Unix seconds, which orders builds")
	manifest.Flags().StringVar(&webArchive, "web", "", "tar.gz of the web/ directory")
	manifest.Flags().StringVar(&out, "out", serverupdate.ManifestName, "where to write the manifest")
	cmd.AddCommand(keygen, publicKey, sign, verify, manifest)
	return cmd
}
