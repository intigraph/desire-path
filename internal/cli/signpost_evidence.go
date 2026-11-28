package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// Bare commands preserve opt-in logging. Both bundle commands explicitly
// select the host path, ignoring per-harness DP_SIGNPOST_LOG differences.
func signpostLogPath(fromShanty bool) string {
	if !fromShanty {
		return os.Getenv("DP_SIGNPOST_LOG")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "" // cannot safely expand a home-relative root
	}
	root := os.Getenv("SHANTY_ROOT")
	if root == "" {
		config := os.Getenv("XDG_CONFIG_HOME")
		if config == "" {
			config = filepath.Join(home, ".config")
		}
		if raw, err := os.ReadFile(filepath.Join(config, "shantytown", "root")); err == nil {
			root = strings.TrimSpace(string(raw))
		}
	}
	if strings.HasPrefix(root, "~/") {
		root = filepath.Join(home, root[2:])
	}
	if !filepath.IsAbs(root) {
		return ""
	}
	return filepath.Join(root, "logs", "dp-signpost-events.jsonl")
}

func signpostEvidenceTime(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("signpost evidence is not a regular file")
	}
	const limit = 262144
	start := max(int64(0), info.Size()-limit)
	raw, err := io.ReadAll(io.NewSectionReader(f, start, limit))
	if err != nil {
		return 0, err
	}
	lines := bytes.Split(raw, []byte{'\n'})
	if start > 0 {
		lines = lines[1:]
	} // clipped first record cannot prove an event
	var best int64
	for _, line := range lines {
		var row struct {
			Timestamp time.Time `json:"timestamp"`
		}
		if json.Unmarshal(line, &row) == nil && !row.Timestamp.IsZero() && row.Timestamp.Unix() > best {
			best = row.Timestamp.Unix()
		}
	}
	if best == 0 {
		return 0, errors.New("no signpost receipt in bounded log tail")
	}
	return best, nil
}

func init() {
	var fromShanty bool
	command := &cobra.Command{
		Use: "signpost-evidence", Args: cobra.NoArgs,
		Short: "Report the newest signpost log receipt timestamp (read-only)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := signpostLogPath(fromShanty)
			if path == "" {
				return errors.New("no signpost log configured")
			}
			timestamp, err := signpostEvidenceTime(path)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), timestamp)
			return err
		},
	}
	command.Flags().BoolVar(&fromShanty, "shanty-log", false, "use the canonical configured host log, ignoring harness overrides")
	hooksCmd.AddCommand(command)
}
