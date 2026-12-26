package convert

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-shellwords"

	"kit.getarcane.app"
)

var (
	valueFlags = map[string]string{
		"--name":           "name",
		"--hostname":       "hostname",
		"-h":               "hostname",
		"--publish":        "ports",
		"--port":           "ports",
		"-p":               "ports",
		"--volume":         "volumes",
		"-v":               "volumes",
		"--mount":          "mount",
		"--env":            "environment",
		"-e":               "environment",
		"--env-file":       "env_file",
		"--network":        "network",
		"--restart":        "restart",
		"--workdir":        "working_dir",
		"-w":               "working_dir",
		"--user":           "user",
		"-u":               "user",
		"--entrypoint":     "entrypoint",
		"--health-cmd":     "healthcheck",
		"--memory":         "memory",
		"-m":               "memory",
		"--cpus":           "cpus",
		"--label":          "labels",
		"-l":               "labels",
		"--ulimit":         "ulimits",
		"--log-driver":     "logging.driver",
		"--log-opt":        "logging.options",
		"--add-host":       "extra_hosts",
		"--dns":            "dns",
		"--gpus":           "gpus",
		"--platform":       "platform",
		"--ip":             "ipv4_address",
		"--network-alias":  "aliases",
		"--pull":           "pull_policy",
		"--stop-signal":    "stop_signal",
		"--stop-timeout":   "stop_grace_period",
		"--cap-add":        "cap_add",
		"--cap-drop":       "cap_drop",
		"--device":         "devices",
		"--group-add":      "group_add",
		"--security-opt":   "security_opt",
		"--add-hosts":      "extra_hosts",
		"--expose":         "expose",
		"--container-name": "name",
	}

	boolFlags = map[string]string{
		"--detach":           "detach",
		"-d":                 "detach",
		"--interactive":      "interactive",
		"-i":                 "interactive",
		"--tty":              "tty",
		"-t":                 "tty",
		"--rm":               "rm",
		"--privileged":       "privileged",
		"--init":             "init",
		"--read-only":        "read_only",
		"--oom-kill-disable": "oom_kill_disable",
	}

	// unsupportedValueFlags are docker run flags with no compose mapping that
	// still take a value, so the value is skipped along with the flag.
	unsupportedValueFlags = []string{
		// docker service create options must consume their values before the image.
		"--config", "--constraint", "--container-label", "--credential-spec", "--endpoint-mode", "--generic-resource",
		"--group", "--host", "--limit-cpu", "--limit-memory", "--limit-pids", "--max-concurrent", "--mode",
		"--placement-pref", "--replicas", "--replicas-max-per-node", "--reserve-cpu", "--reserve-memory",
		"--restart-condition", "--restart-delay", "--restart-max-attempts", "--restart-window",
		"--rollback-delay", "--rollback-failure-action", "--rollback-max-failure-ratio", "--rollback-monitor",
		"--rollback-order", "--rollback-parallelism", "--secret", "--stop-grace-period", "--update-delay",
		"--update-failure-action", "--update-max-failure-ratio", "--update-monitor", "--update-order", "--update-parallelism",
		"--annotation", "--attach", "-a", "--blkio-weight", "--blkio-weight-device",
		"--cgroup-parent", "--cgroupns", "--cidfile", "--cpu-period", "--cpu-quota",
		"--cpu-rt-period", "--cpu-rt-runtime", "--cpu-shares", "-c", "--cpuset-cpus",
		"--cpuset-mems", "--detach-keys", "--device-cgroup-rule", "--device-read-bps",
		"--device-read-iops", "--device-write-bps", "--device-write-iops", "--dns-option",
		"--dns-search", "--domainname", "--health-interval", "--health-retries",
		"--health-start-interval", "--health-start-period", "--health-timeout", "--ip6",
		"--ipc", "--isolation", "--kernel-memory", "--label-file", "--link", "--link-local-ip",
		"--mac-address", "--memory-reservation", "--memory-swap", "--memory-swappiness",
		"--oom-score-adj", "--pid", "--pids-limit", "--runtime", "--shm-size", "--storage-opt",
		"--sysctl", "--tmpfs", "--umask", "--userns", "--uts", "--volume-driver", "--volumes-from",
	}
)

func Parse(input string) ([]RunCommand, error) {
	normalized := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(input, "\r\n", "\n"), "\\\n", " "))
	if normalized == "" {
		return nil, NewParseError("docker command must be a non-empty string")
	}

	var statements [][]string
	for normalized != "" {
		line, rest := cutLogicalLine(normalized)
		parsed, err := splitLine(line)
		if err != nil {
			return nil, NewParseError("parse command tokens: %v", err)
		}
		statements = append(statements, parsed...)
		normalized = rest
	}
	commands := make([]RunCommand, 0, len(statements))
	for _, statement := range statements {
		tokens, ok := trimCommandPrefix(statement)
		if !ok {
			return nil, NewParseError("expected docker or podman run/create command")
		}

		cmd, parseErr := parseRunTokens(tokens)
		if parseErr != nil {
			return nil, parseErr
		}
		commands = append(commands, cmd)
	}

	if len(commands) == 0 {
		return nil, NewParseError("no docker commands found")
	}

	return commands, nil
}

// cutLogicalLine finds the next unquoted newline without retrying the
// tokenizer on every growing prefix. Leave tokenization to go-shellwords.
func cutLogicalLine(input string) (string, string) {
	var closing byte
	wordStart := true
	for i := 0; i < len(input); i++ {
		c := input[i]
		if c == '\\' && closing != '\'' {
			i++
			wordStart = false
			continue
		}
		if closing != 0 {
			if c == closing {
				closing = 0
			}
			continue
		}
		switch c {
		case '\n':
			return input[:i], input[i+1:]
		case '#':
			if wordStart {
				_, rest, _ := strings.Cut(input[i:], "\n")
				return input[:i], rest
			}
		case '\'', '"', '`':
			closing = c
		case '$':
			if i+1 < len(input) && input[i+1] == '(' {
				closing = ')'
				i++
			}
		}
		wordStart = c == ' ' || c == '\t' || c == '\r' || c == ';' || c == '&' || c == '|'
	}
	return input, ""
}

// splitLine splits one logical line on the shell control operators
// "&&", "||", ";", "&" and "|". go-shellwords stops at each operator and
// reports its rune position; redirections are rejected because a compose
// service has nowhere to send them.
func splitLine(line string) ([][]string, error) {
	var statements [][]string
	for {
		parser := &shellwords.Parser{ParseComment: true}
		tokens, err := parser.Parse(line)
		if err != nil {
			return nil, err
		}
		if len(tokens) > 0 {
			statements = append(statements, tokens)
		}
		if parser.Position < 0 {
			return statements, nil
		}

		rest := line[len(string([]rune(line)[:parser.Position])):]
		width := 1
		switch {
		case strings.HasPrefix(rest, "&&"), strings.HasPrefix(rest, "||"):
			width = 2
		case strings.HasPrefix(rest, "&>"), rest[0] == '<', rest[0] == '>', rest[0] >= '0' && rest[0] <= '9':
			return nil, fmt.Errorf("unsupported shell redirection near %q", rest)
		}
		line = rest[width:]
	}
}

func trimCommandPrefix(tokens []string) ([]string, bool) {
	if len(tokens) < 2 || (tokens[0] != "docker" && tokens[0] != "podman") {
		return nil, false
	}
	switch {
	case tokens[1] == "run" || tokens[1] == "create":
		return tokens[2:], true
	case len(tokens) >= 3 && tokens[1] == "container" && tokens[2] == "run":
		return tokens[3:], true
	case len(tokens) >= 3 && tokens[1] == "service" && tokens[2] == "create":
		return tokens[3:], true
	default:
		return nil, false
	}
}

func parseRunTokens(tokens []string) (RunCommand, error) {
	var image, name, entrypoint string
	var command []string
	var flags []Flag
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token == "--" {
			i++
			if i < len(tokens) {
				image = tokens[i]
				command = append(command, tokens[i+1:]...)
			}
			break
		}
		if strings.HasPrefix(token, "-") {
			// In a shorthand cluster only the final flag can consume a value.
			for len(token) > 2 && token[1] != '-' {
				mapped, ok := boolFlags[token[:2]]
				if !ok {
					break
				}
				if token[2] == '=' {
					enabled, err := strconv.ParseBool(token[3:])
					if err != nil {
						return RunCommand{}, NewParseError("invalid boolean %q for %s flag", token[3:], token[:2])
					}
					flags = append(flags, Flag{Name: mapped, Value: strconv.FormatBool(enabled)})
					token = ""
					break
				}
				flags = append(flags, Flag{Name: mapped, Value: "true"})
				token = "-" + token[2:]
			}
			if token == "" {
				continue
			}
			flag, value, consumed, err := parseFlag(token, tokens, i)
			if err != nil {
				return RunCommand{Name: name, Entrypoint: entrypoint, Flags: flags}, err
			}
			if flag != "" {
				if flag == "name" {
					name = value
				}
				if flag == "entrypoint" {
					entrypoint = value
				}
				flags = append(flags, Flag{Name: flag, Value: value})
			}
			i += consumed
			continue
		}

		image = token
		command = append(command, tokens[i+1:]...)
		break
	}

	return RunCommand{
		Image:      image,
		Name:       name,
		Command:    command,
		Entrypoint: entrypoint,
		Flags:      flags,
	}, kit.Ternary(image == "", NewParseError("no Docker image specified in command"), nil)
}

func parseFlag(token string, tokens []string, index int) (string, string, int, error) {
	if strings.HasPrefix(token, "--") {
		name, value, hasValue := strings.Cut(token, "=")
		if mapped, ok := boolFlags[name]; ok {
			if !hasValue {
				return mapped, "true", 0, nil
			}
			enabled, err := strconv.ParseBool(value)
			if err != nil {
				return "", "", 0, NewParseError("invalid boolean %q for %s flag", value, name)
			}
			return mapped, strconv.FormatBool(enabled), 0, nil
		}
		if mapped, ok := valueFlags[name]; ok {
			if hasValue {
				return mapped, value, 0, nil
			}
			if index+1 >= len(tokens) {
				return "", "", 0, NewParseError("missing value for %s flag", name)
			}
			return mapped, tokens[index+1], 1, nil
		}
		if !hasValue && slices.Contains(unsupportedValueFlags, name) {
			if index+1 >= len(tokens) {
				return "", "", 0, NewParseError("missing value for %s flag", name)
			}
			return "ignored", token + "=" + tokens[index+1], 1, nil
		}
		if !hasValue && index+2 < len(tokens) && !strings.HasPrefix(tokens[index+1], "-") && !slices.Contains([]string{
			"--publish-all", "--no-healthcheck", "--no-resolve-image", "--quiet", "--with-registry-auth", "--sig-proxy", "--use-api-socket",
		}, name) {
			return "", "", 0, NewParseError("ambiguous value after unsupported flag %s", name)
		}
		return "ignored", token, 0, nil
	}

	if len(token) > 2 {
		if mapped, ok := valueFlags[token[:2]]; ok {
			return mapped, strings.TrimPrefix(token[2:], "="), 0, nil
		}
	}
	if mapped, ok := valueFlags[token]; ok {
		if index+1 >= len(tokens) {
			return "", "", 0, NewParseError("missing value for %s flag", token)
		}
		return mapped, tokens[index+1], 1, nil
	}
	if mapped, ok := boolFlags[token]; ok {
		return mapped, "true", 0, nil
	}
	if slices.Contains(unsupportedValueFlags, token) {
		if index+1 >= len(tokens) {
			return "", "", 0, NewParseError("missing value for %s flag", token)
		}
		return "ignored", token + " " + tokens[index+1], 1, nil
	}
	return "ignored", token, 0, nil
}
