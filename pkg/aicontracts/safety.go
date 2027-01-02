// Package aicontracts safety utilities for AI operations.
// These pure functions are used by both the investigation orchestrator and
// remediation engine to classify and validate commands.
package aicontracts

import (
	"regexp"
	"slices"
	"strings"
)

// BlockedCommands is the canonical list of command patterns that must never be
// executed by any automated system (investigation, remediation, or chat).
var BlockedCommands = []string{
	// File/disk destruction
	"rm -rf",
	"rm -r",
	"rm -f",
	"rmdir",
	"dd if=",
	"mkfs",
	"fdisk",
	"wipefs",
	"shred",
	// Disk/partition manipulation
	"> /dev/sd",
	"format",
	"parted",
	// Proxmox VM/container destruction
	"pct destroy",
	"qm destroy",
	"pvecm delnode",
	"zfs destroy",
	"zpool destroy",
	// Docker/container destruction
	"docker rm -f",
	"docker system prune",
	"docker volume rm",
	"docker image prune",
	"podman rm -f",
	// Package removal
	"apt remove",
	"apt purge",
	"apt autoremove",
	"yum remove",
	"dnf remove",
	"pacman -R",
	// Service disruption
	"systemctl stop",
	"systemctl disable",
	"service stop",
	"killall",
	"pkill",
	// Network disruption
	"iptables -F",
	"ip link delete",
	"ifdown",
	// System shutdown/reboot
	"shutdown",
	"poweroff",
	"reboot",
	"init 0",
	"init 6",
	// Database destruction
	"DROP DATABASE",
	"DROP TABLE",
	"TRUNCATE",
}

// DestructivePatterns is an alias for BlockedCommands for backward compatibility.
var DestructivePatterns = BlockedCommands

// normalizeCommandForCheck strips shell quoting, escape characters, and
// normalizes whitespace so that patterns like `'rm' -rf`, `\rm -rf`, or
// `rm\t-rf` are still matched against the blocked list.
func normalizeCommandForCheck(cmd string) string {
	replacer := strings.NewReplacer(
		"\\", "",
		"'", "",
		"\"", "",
		"`", "",
	)
	result := replacer.Replace(cmd)
	fields := strings.Fields(result)
	return strings.Join(fields, " ")
}

// IsBlockedCommand checks if a command contains any blocked pattern (case-insensitive).
// The command is normalized to strip quoting/escaping before pattern matching.
func IsBlockedCommand(command string) bool {
	if command == "" {
		return false
	}
	cmdLower := strings.ToLower(normalizeCommandForCheck(command))
	for _, pattern := range BlockedCommands {
		if strings.Contains(cmdLower, strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}

// IsDestructiveCommand checks if a command matches destructive patterns (case-insensitive).
// Functionally identical to IsBlockedCommand.
func IsDestructiveCommand(command string) bool {
	return IsBlockedCommand(command)
}

// ClassifyAutomationRisk classifies a command for governed autonomous execution.
// It is intentionally stricter than approval-list risk display: unknown write
// commands are high risk until Pulse can prove they are safe enough to run
// without an operator decision.
func ClassifyAutomationRisk(command string) RiskLevel {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return RiskHigh
	}
	if IsBlockedCommand(cmd) {
		return RiskCritical
	}
	if containsStdoutRedirection(cmd) || containsAutomationRiskPattern(cmd, highAutomationRiskPatterns) {
		return RiskHigh
	}
	if IsReadOnlyCommand(cmd) {
		return RiskLow
	}
	if containsAutomationRiskPattern(cmd, mediumAutomationRiskPatterns) {
		return RiskMedium
	}
	return RiskHigh
}

var highAutomationRiskPatterns = []string{
	"rm ", "rm\t", "rmdir",
	"shutdown", "reboot", "poweroff", "halt",
	"systemctl restart", "systemctl stop", "systemctl start",
	"systemctl enable", "systemctl disable",
	"service ",
	"apt ", "apt-get ", "yum ", "dnf ", "pacman ", "apk ", "brew ",
	"pip install", "pip uninstall", "npm install", "npm uninstall", "cargo install",
	"docker rm", "docker stop", "docker kill", "docker restart", "docker exec",
	"kubectl exec",
	"kill ", "killall ", "pkill ",
	"dd ", "mkfs", "fdisk", "parted", "mkswap",
	"iptables", "firewall-cmd", "ufw ",
	"truncate",
	"chmod ", "chown ", "chgrp ",
	"useradd", "userdel", "usermod", "passwd", "chpasswd",
	"crontab -", "visudo", "vipw",
	"mount ", "umount ", "modprobe", "rmmod", "insmod", "sysctl -w",
	"sudo",
	"| tee ",
}

var mediumAutomationRiskPatterns = []string{
	"mv ", "cp ",
	"sed -i", "awk -i",
	"touch ", "mkdir ",
	"wget -o", "wget --output",
	"tar -x", "tar x", "unzip ", "gunzip ",
}

func containsAutomationRiskPattern(command string, patterns []string) bool {
	cmdLower := strings.ToLower(command)
	for _, pattern := range patterns {
		if strings.Contains(cmdLower, pattern) {
			return true
		}
	}
	return false
}

func containsStdoutRedirection(command string) bool {
	for i := 0; i < len(command); i++ {
		if command[i] != '>' {
			continue
		}
		if i > 0 && command[i-1] == '2' {
			target := strings.TrimLeft(command[i+1:], " \t")
			if rest, ok := strings.CutPrefix(target, "/dev/null"); ok && (rest == "" || strings.ContainsAny(rest[:1], " \t|;&")) {
				continue
			}
			if strings.HasPrefix(target, "&1") {
				continue
			}
		}
		return true
	}
	return false
}

// ReadOnlyPatterns defines commands that are safe to execute without approval.
var ReadOnlyPatterns = []string{
	// File/system inspection
	"cat ", "head ", "tail ", "less ", "more ",
	"ls ", "ls", "ll ", "ll", "dir ", "find ", "locate ",
	"which ", "whereis ", "file ", "stat ", "wc ",
	// System info
	"df ", "df", "du ", "free", "free ", "uptime",
	"uname ", "uname", "hostname", "whoami",
	"id ", "id", "date", "env", "printenv",
	"lscpu", "lsmem", "lsblk", "lspci", "lsusb", "lsof",
	"dmidecode", "hwinfo", "inxi",
	// Process inspection
	"ps ", "ps", "top -bn1", "top -b -n1", "pgrep ", "pidof ", "pstree",
	// Network inspection
	"netstat", "ss ", "ss",
	"ip addr", "ip a", "ip link", "ip route", "ip r",
	"ifconfig", "arp ", "arp",
	"ping -c", "traceroute", "tracepath",
	"dig ", "nslookup ", "host ", "getent ",
	// Logs and journals
	"journalctl", "dmesg", "last", "lastlog", "who", "w",
	// Service status (read-only)
	"systemctl status", "systemctl is-active", "systemctl is-enabled",
	"systemctl list-units", "systemctl list-timers",
	"service status", "service --status-all",
	// Proxmox read-only
	"pct list", "pct status", "pct config", "pct df",
	"qm list", "qm status", "qm config", "qm guest cmd",
	"pvesh get", "pvecm status", "pvecm nodes", "pveversion", "pvesm status",
	"zpool status", "zpool list", "zfs list", "zfs get",
	// Docker read-only
	"docker ps", "docker images", "docker logs", "docker inspect",
	"docker stats", "docker top", "docker port",
	"docker network ls", "docker network inspect",
	"docker volume ls", "docker volume inspect",
	"docker info", "docker version",
	"docker-compose ps", "docker compose ps",
	// Kubernetes read-only
	"kubectl get", "kubectl describe", "kubectl logs", "kubectl top",
	"kubectl cluster-info", "kubectl config view",
	"kubectl api-resources", "kubectl explain",
	// Package info (read-only)
	"apt list", "apt show", "apt-cache",
	"dpkg -l", "dpkg --list", "dpkg -s",
	"rpm -q", "rpm -qa", "yum list", "dnf list",
	"pacman -Q", "apk list",
	// Hardware/temperature
	"sensors", "hddtemp", "smartctl",
	"nvme list", "nvme smart-log",
	"mdadm --detail",
	"cat /proc/", "cat /sys/",
}

// containsShellChaining checks if a command contains shell operators that could
// chain a write operation after a read-only command.
func containsShellChaining(command string) bool {
	dangerousPatterns := []string{
		"&&", "||",
		"$(", ">(", "<(",
		";", "`",
		"\n",
	}
	for _, p := range dangerousPatterns {
		if strings.Contains(command, p) {
			return true
		}
	}
	if strings.Contains(command, "&") {
		return true
	}
	if strings.Contains(command, "(") {
		return true
	}
	return false
}

// IsReadOnlyCommand checks if a command is safe to execute without approval.
func IsReadOnlyCommand(command string) bool {
	normalizedCmd := strings.TrimSpace(strings.ToLower(command))
	if normalizedCmd == "" {
		return false
	}
	if containsShellChaining(command) || containsStdoutRedirection(command) {
		return false
	}
	if strings.Contains(command, "|") {
		parts := strings.Split(command, "|")
		for _, part := range parts {
			partCmd := strings.TrimSpace(part)
			if isSafePipeCommand(partCmd) {
				continue
			}
			if !isReadOnlyPart(partCmd) {
				return false
			}
		}
		return true
	}
	return isReadOnlyPart(command)
}

func isReadOnlyPart(cmd string) bool {
	normalizedCmd := strings.TrimSpace(strings.ToLower(cmd))
	fields, known := shellWords(cmd)
	if !known || hasMutatingArguments(fields) {
		return false
	}
	for _, pattern := range ReadOnlyPatterns {
		rest, matched := strings.CutPrefix(normalizedCmd, strings.ToLower(pattern))
		if !matched {
			continue
		}
		// The pattern must end where a word ends, so "w" is not "wget" and
		// "ps" is not "psql". Patterns ending in / name a directory, and an
		// option may carry more letters or its value, as in rpm -ql or ping -c4.
		words := strings.Fields(pattern)
		if rest == "" || strings.HasSuffix(pattern, " ") || strings.HasSuffix(pattern, "/") ||
			strings.HasPrefix(words[len(words)-1], "-") ||
			strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t") {
			return true
		}
	}
	return false
}

// shellWords splits a command into words the way a shell does, joining quoted
// and escaped pieces. It reports false when the words can't be known from the
// text: a quote left open, as when a command is cut at a quoted |, or an unquoted
// variable or brace list that the shell would expand.
func shellWords(cmd string) ([]string, bool) {
	var words []string
	var word strings.Builder
	var quote rune
	inWord, escaped, inBrace := false, false, false
	for _, c := range cmd {
		switch {
		case escaped:
			word.WriteRune(c)
			escaped = false
		case c == '\\' && quote != '\'':
			inWord, escaped = true, true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == ' ' || c == '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		case c == '$', inBrace && (c == ',' || c == '.'):
			return nil, false
		default:
			if c == '{' || c == '}' {
				inBrace = c == '{'
			}
			word.WriteRune(c)
			inWord = true
		}
	}
	if quote != 0 || escaped {
		return nil, false
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, true
}

// hasMutatingArguments reports inspection tools whose arguments turn them into
// a change. Case matters: ss -k and smartctl -x print, ss -K and smartctl -X act.
func hasMutatingArguments(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	args := make([]string, 0, len(fields)-1)
	var words []string
	for _, field := range fields[1:] {
		args = append(args, field)
		if !strings.HasPrefix(field, "-") {
			words = append(words, strings.ToLower(field))
		}
	}
	// option matches whole long options, with or without a value, and letters
	// anywhere in a group of short ones.
	option := func(letters string, long ...string) bool {
		for _, arg := range args {
			if name, isLong := strings.CutPrefix(arg, "--"); isLong {
				name, _, _ = strings.Cut(strings.ToLower(name), "=")
				for _, prefix := range long {
					if name != "" && strings.HasPrefix(name, prefix) {
						return true
					}
				}
			} else if strings.HasPrefix(arg, "-") && letters != "" && strings.ContainsAny(arg[1:], letters) {
				return true
			}
		}
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "find":
		for _, arg := range args {
			switch strings.ToLower(arg) {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				return true
			}
		}
	case "ip":
		// ip accepts shortened verbs ("ip l s" is set), so name the ones that read.
		if len(words) > 1 {
			switch words[1] {
			case "show", "list", "lst", "ls", "sh", "get":
			default:
				return true
			}
		}
	case "ifconfig":
		return len(words) > 1
	case "arp":
		return option("dsf", "delete", "set", "file")
	case "ss":
		return option("KD", "kill", "diag")
	case "dmidecode":
		return option("", "dump-bin")
	case "file":
		return option("C", "compile")
	case "hwinfo":
		return option("", "log", "save", "dump-db")
	case "inxi":
		return option("U", "update")
	case "kubectl":
		return option("", "output-dir")
	case "lastlog":
		return option("CS", "clear", "set")
	case "less":
		return option("oO", "log-file")
	case "journalctl":
		return option("", "cursor-file", "vacuum", "rotate", "flush", "sync", "relinquish-var", "smart-relinquish-var", "setup-keys", "update-catalog")
	case "dmesg":
		return option("CcDEn", "clear", "read-clear", "console-")
	case "sensors":
		return option("s", "set")
	case "smartctl":
		for _, arg := range args {
			switch {
			case strings.HasPrefix(arg, "--"):
				if option("", "smart", "offlineauto", "saveauto", "set", "test", "abort") {
					return true
				}
			case strings.HasPrefix(arg, "-"):
				// Letters after one that takes a value belong to that value.
				flags := arg[1:]
				if i := strings.IndexAny(flags, "lnrdqbfvTFgBP"); i >= 0 {
					flags = flags[:i]
				}
				if strings.ContainsAny(flags, "soSXt") {
					return true
				}
			}
			switch {
			case strings.Contains(arg, "reset"), strings.Contains(arg, "scterc,"), strings.Contains(arg, "scttemphist"), strings.Contains(arg, "scttempint,"):
				return true
			}
		}
	case "date":
		for i, arg := range args {
			lower := strings.ToLower(arg)
			if strings.HasPrefix(lower, "-s") || strings.HasPrefix(lower, "--set") {
				return true
			}
			// A bare word that is not a format or an option's value sets the clock.
			if !strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "+") {
				belongsToEarlier := false
				for _, earlier := range args[:i] {
					switch earlier {
					case "-d", "--date", "-r", "--reference", "-f", "--file":
						belongsToEarlier = true
					}
					belongsToEarlier = belongsToEarlier || strings.HasPrefix(earlier, "+")
				}
				if !belongsToEarlier {
					return true
				}
			}
		}
	case "hostname":
		// Any word that is not an option becomes the new name.
		return len(words) > 0 || option("Fb", "file", "boot")
	case "env":
		// Any word that is not an option is a variable or program to run.
		return len(words) > 0 || option("S", "split-string")
	case "qm":
		if len(words) > 1 && words[0] == "guest" && words[1] == "cmd" {
			if len(words) < 4 {
				return true
			}
			switch words[3] {
			case "fsfreeze-status", "info", "network-get-interfaces", "ping":
			default:
				return !strings.HasPrefix(words[3], "get-")
			}
		}
	}
	return false
}

func isSafePipeCommand(cmd string) bool {
	safePipePatterns := []string{
		"grep", "egrep", "fgrep",
		"awk", "sed",
		"sort", "uniq", "wc",
		"head", "tail",
		"cut", "tr",
		"less", "more",
		"jq", "yq",
		"column", "tee /dev/null",
		"xargs echo",
	}
	normalizedCmd := strings.TrimSpace(strings.ToLower(cmd))
	for _, pattern := range safePipePatterns {
		rest, matched := strings.CutPrefix(normalizedCmd, pattern)
		if matched && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			args, known := shellWords(strings.TrimSpace(cmd)[len(pattern):])
			return known && !filterWrites(pattern, args)
		}
	}
	return false
}

// sedPrints matches sed scripts that only select, drop or change lines on their
// way through: an optional address, then p, d, q or =, or s with plain flags.
var sedPrints = regexp.MustCompile(`^(([0-9]+|\$|/[^/\\]*/)(,([0-9]+|\$|/[^/\\]*/))?)?([pdq=]|s(/[^/\\]*/[^/\\]*/|#[^#\\]*#[^#\\]*#|,[^,\\]*,[^,\\]*,)[gpiI0-9]*)$`)

// filterWrites reports text filters told to write a file or run a script.
func filterWrites(name string, args []string) bool {
	files, sedScripts := 0, 0
	for i, arg := range args {
		long := strings.HasPrefix(arg, "--")
		short := !long && len(arg) > 1 && arg[0] == '-'
		hasLong := func(prefixes ...string) bool {
			for _, prefix := range prefixes {
				if strings.HasPrefix(arg, prefix) {
					return true
				}
			}
			return false
		}
		switch name {
		case "tee /dev/null":
			return true
		case "sort":
			if (short && strings.Contains(arg, "o")) || hasLong("--o", "--compress") {
				return true
			}
		case "uniq":
			// The second file named is the one written.
			if !short && !long && (i == 0 || !slices.Contains([]string{"-f", "-s", "-w"}, args[i-1])) {
				if files++; files > 1 {
					return true
				}
			}
		case "less":
			if (short && strings.ContainsAny(arg, "oO")) || hasLong("--log-file", "--LOG-FILE") {
				return true
			}
		case "awk":
			if (short && strings.ContainsRune("fieEdop", rune(arg[1]))) ||
				hasLong("--file", "--include", "--exec", "--source", "--dump", "--pretty", "--profile", "--debug") {
				return true
			}
		case "yq":
			if (short && strings.ContainsAny(arg, "is")) || hasLong("--in", "--split") {
				return true
			}
		case "sed":
			switch {
			case long:
				if arg != "--quiet" && arg != "--silent" && arg != "--regexp-extended" {
					return true
				}
			case short:
				if strings.Trim(arg[1:], "nrEe") != "" {
					return true
				}
			case sedScripts == 0 || strings.HasSuffix(args[i-1], "e") && strings.HasPrefix(args[i-1], "-"):
				sedScripts++
				if !sedPrints.MatchString(arg) {
					return true
				}
			}
		}
	}
	return false
}
