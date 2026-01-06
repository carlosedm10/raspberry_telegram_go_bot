package makefile

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var (
	phonyRe  = regexp.MustCompile(`^\s*\.PHONY:\s*(.*)\s*$`)
	targetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func ParsePhonyTargets(makefilePath string) ([]string, error) {
	b, err := os.ReadFile(makefilePath)
	if err != nil {
		return nil, err
	}

	sc := bufio.NewScanner(bytes.NewReader(b))
	var targets []string
	for sc.Scan() {
		line := sc.Text()
		m := phonyRe.FindStringSubmatch(line)
		if len(m) != 2 {
			continue
		}
		fields := strings.Fields(m[1])
		for _, f := range fields {
			if targetRe.MatchString(f) {
				targets = append(targets, f)
			}
		}
		break
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, errors.New("could not find .PHONY targets in Makefile")
	}
	return targets, nil
}

type RunConfig struct {
	Backend      string // "direct" or "sudo-wrapper"
	MakefilePath string
	PiActionsCmd string
	Target       string
}

func RunTarget(ctx context.Context, cfg RunConfig) (string, error) {
	if !targetRe.MatchString(cfg.Target) {
		return "", fmt.Errorf("invalid target")
	}

	var cmd *exec.Cmd
	switch cfg.Backend {
	case "direct":
		cmd = exec.CommandContext(ctx, "make", "-f", cfg.MakefilePath, cfg.Target)
	case "sudo-wrapper":
		if strings.TrimSpace(cfg.PiActionsCmd) == "" {
			return "", fmt.Errorf("PI_ACTIONS_CMD is required for sudo-wrapper")
		}
		// -n: non-interactive
		cmd = exec.CommandContext(ctx, "sudo", "-n", cfg.PiActionsCmd, "make", cfg.Target)
	default:
		return "", fmt.Errorf("unknown backend: %s", cfg.Backend)
	}

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}


