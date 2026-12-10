package tools

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/sipeed/picoclaw/pkg/approvals"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// ClassPolicy is what the guard does when a command matches a class.
type ClassPolicy string

const (
	// PolicyBlock refuses the command outright (no approval possible).
	PolicyBlock ClassPolicy = "block"
	// PolicyAsk refuses the command but offers a one-shot user approval.
	PolicyAsk ClassPolicy = "ask"
	// PolicyAllow lets the command through the class layer.
	PolicyAllow ClassPolicy = "allow"
)

// ParseClassPolicy converts a config string into a policy, defaulting to none.
func ParseClassPolicy(raw string) (ClassPolicy, bool) {
	switch ClassPolicy(strings.ToLower(strings.TrimSpace(raw))) {
	case PolicyBlock:
		return PolicyBlock, true
	case PolicyAsk:
		return PolicyAsk, true
	case PolicyAllow:
		return PolicyAllow, true
	}
	return "", false
}

type commandClass struct {
	Name     string
	Default  ClassPolicy
	Patterns []*regexp.Regexp
	// RawPatterns are matched against the original text, not the lowercased
	// one, for cases where letter case carries meaning.
	RawPatterns []*regexp.Regexp
}

func mustClasses(name string, policy ClassPolicy, patterns ...string) commandClass {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		compiled = append(compiled, regexp.MustCompile(p))
	}
	return commandClass{Name: name, Default: policy, Patterns: compiled}
}

// withRawPatterns adds case-sensitive patterns to an existing class. Use it when
// the flag's case is the whole difference: `git branch -D` forces deletion of an
// unmerged branch, while `-d` refuses to.
func withRawPatterns(c commandClass, patterns ...string) commandClass {
	for _, p := range patterns {
		c.RawPatterns = append(c.RawPatterns, regexp.MustCompile(p))
	}
	return c
}

// commandClassDefs is ordered: blocking classes are listed first so that a
// command hitting both a block and an ask class fails closed.
var commandClassDefs = []commandClass{
	mustClasses("disk", PolicyBlock,
		`(^|[^-\w])\b(format|mkfs(\.\w+)?|diskpart)\b\s`,
		`\bdd\s+if=`,
		`>\s*/dev/(sd[a-z]|hd[a-z]|vd[a-z]|xvd[a-z]|nvme\d|mmcblk\d|loop\d|dm-\d|md\d|sr\d|nbd\d)`,
		`\b(shutdown|reboot|poweroff|halt)\b`,
		`\bswapoff\b`,
		`\bfdisk\b`,
		`\bparted\b`,
		`:\(\)\s*\{.*\};\s*:`,
	),
	mustClasses("privileged", PolicyBlock,
		`\bsudo\b`,
		`\bdoas\b`,
		`\bchown\b`,
		`\bchmod\s+([1-7][0-7]{3}|[ugoa]*\+[sw])\b`,
		`\bsetcap\b`,
	),
	mustClasses("package-install", PolicyBlock,
		`\bnpm\s+install\s+-g\b`,
		`\bpip\s+install\s+--user\b`,
		`\bapt\s+(install|remove|purge)\b`,
		`\bapt-get\s+(install|remove|purge)\b`,
		`\byum\s+(install|remove)\b`,
		`\bdnf\s+(install|remove)\b`,
		`\bapk\s+add\b`,
	),
	mustClasses("pipe-to-shell", PolicyBlock,
		`\|\s*sh\b`,
		`\|\s*bash\b`,
		`\bcurl\b.*\|\s*(sh|bash)`,
		`\bwget\b.*\|\s*(sh|bash)`,
		`\$\(\s*curl\s+`,
		`\$\(\s*wget\s+`,
	),
	mustClasses("eval", PolicyBlock,
		`\beval\b`,
	),
	mustClasses("container", PolicyBlock,
		`\bdocker\s+(run|exec)\b`,
		`\bpodman\s+(run|exec)\b`,
	),
	mustClasses("ssh-remote", PolicyBlock,
		`\bssh\b.*@`,
	),

	// Ask classes: refused once, then allowed after `/approve <id>`.
	withRawPatterns(mustClasses("git-destructive", PolicyAsk,
		`\bgit\s+push\b[^|;&]*\s(--force(-with-lease)?|--mirror|--delete|--all|-f)\b`,
		`\bgit\s+push\b[^|;&]*\s\+`,
		`\bgit\s+force\b`,
		`\bgit\s+reset\s+--hard\b`,
		`\bgit\s+clean\s+-[a-z]*[fdx]`,
		// `-d`/`--delete` alone is safe (git refuses to drop an unmerged branch);
		// forcing the delete is what asks.
		`\bgit\s+branch\b[^|;&]*\s(--force|-[a-zA-Z]*f[a-zA-Z]*)\b`,
		`\bgit\s+checkout\s+--\s`,
	),
		`\bgit\s+branch\b[^|;&]*\s-[a-zA-Z]*D[a-zA-Z]*\b`,
	),
	mustClasses("fs-delete", PolicyAsk,
		`\brm\s+-[rRf]{1,3}\b`,
		`\bdel\s+/[fq]\b`,
		`\brmdir\s+/s\b`,
		`;\s*rm\s+-[rRf]`,
		`&&\s*rm\s+-[rRf]`,
		`\|\|\s*rm\s+-[rRf]`,
		`\btruncate\s+-s\s*0\b`,
		`\bshred\b`,
		`\bfind\b[^|;&]*\s-delete\b`,
	),
	mustClasses("process-kill", PolicyAsk,
		`\bpkill\b`,
		`\bkillall\b`,
		`\bkill\s+(-[0-9]+\s+)?-1\b`,
	),
	// System binary / service file replacement: installing a new executable
	// or unit file while a service may be running can break a live system
	// (case 10.12.2026: test build overwrote /usr/local/bin/picoclaw and the
	// running process died with "Text file busy"). Asks for /approve.
	mustClasses("system-binary", PolicyAsk,
		`(^|[^-\w/])\b(cp|mv|install|tee)\b[^|;&]*(/usr/(local/)?bin/|/usr/sbin/|/etc/systemd/system/|/lib/systemd/system/|/usr/lib/systemd/system/)`,
		`(^|[^-\w/])\b(cp|mv|install|tee)\b[^|;&]*\s+(/usr/(local/)?bin|/usr/sbin|/etc/systemd/system|/lib/systemd/system|/usr/lib/systemd/system)\s*($|[|;&\s])`,
	),

	// Heredocs are not dangerous by themselves: the body is checked against the
	// same class list, so `cat <<EOF ... rm -rf / ... EOF` still asks.
	mustClasses("heredoc", PolicyAllow,
		`<<`,
	),
}

// defaultClassPolicies returns the shipped policies by class name.
func defaultClassPolicies() map[string]ClassPolicy {
	out := make(map[string]ClassPolicy, len(commandClassDefs))
	for _, c := range commandClassDefs {
		out[c.Name] = c.Default
	}
	return out
}

// classPatterns returns compiled patterns of every class that is not allowed,
// i.e. the set used for inline-command bodies that cannot be approved.
func classPatterns(policies map[string]ClassPolicy) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, 48)
	for _, c := range commandClassDefs {
		if policies[c.Name] == PolicyAllow {
			continue
		}
		out = append(out, c.Patterns...)
	}
	return out
}

// classifyCommand finds the first class matching command. Blocking classes are
// checked before ask classes regardless of the map order.
func classifyCommand(command string, policies map[string]ClassPolicy) (string, ClassPolicy, bool) {
	lower := strings.ToLower(command)
	for _, c := range commandClassDefs {
		policy := policies[c.Name]
		if policy != PolicyBlock {
			continue
		}
		for _, p := range c.Patterns {
			if p.MatchString(lower) {
				return c.Name, PolicyBlock, true
			}
		}
	}
	// Case-sensitive ask patterns run on the raw text: lowercasing would erase
	// the difference between `git branch -D` and the safe `-d`.
	for _, c := range commandClassDefs {
		if policies[c.Name] != PolicyAsk {
			continue
		}
		for _, p := range c.RawPatterns {
			if p.MatchString(command) {
				return c.Name, PolicyAsk, true
			}
		}
	}
	for _, c := range commandClassDefs {
		policy := policies[c.Name]
		if policy != PolicyAsk && policy != PolicyAllow {
			continue
		}
		for _, p := range c.Patterns {
			if p.MatchString(lower) {
				return c.Name, policy, true
			}
		}
	}
	return "", "", false
}

// inlineGuardPatterns is the pattern set used for inline command bodies
// (`$(...)`, backticks, `${...}`). Approvals cannot reach inside a substitution,
// so ask classes are treated as blocking there and only the legacy block list is
// reused as-is.
func (t *ExecTool) inlineGuardPatterns() []*regexp.Regexp {
	if !t.classGuardEnabled {
		return t.denyPatterns
	}
	patterns := make([]*regexp.Regexp, 0, len(t.denyPatterns)+48)
	patterns = append(patterns, t.denyPatterns...)
	patterns = append(patterns, classPatterns(t.commandClasses)...)
	return patterns
}

// checkClassPolicy applies the class layer to a command.
//
// It returns a non-empty message when the command must not run. The second
// return value is true when the command is exempt from the legacy deny list
// (allowed by policy, or covered by a live approval).
func (t *ExecTool) checkClassPolicy(command string) (string, bool) {
	if !t.classGuardEnabled || len(t.commandClasses) == 0 {
		return "", false
	}
	name, policy, ok := classifyCommand(command, t.commandClasses)
	if !ok {
		return "", false
	}
	switch policy {
	case PolicyAllow:
		return "", true
	case PolicyAsk:
		if t.approvals != nil && t.approvals.Consume(command) {
			logger.InfoCF("tools", "command approved by user", map[string]any{
				"class": name,
			})
			return "", true
		}
		id := ""
		if t.approvals != nil {
			var err error
			id, err = t.approvals.Request(command, name, approvals.DefaultTTL)
			if err != nil {
				logger.WarnCF("tools", "approval request failed", map[string]any{
					"class": name,
					"error": err.Error(),
				})
				id = ""
			}
		}
		if id == "" {
			return fmt.Sprintf(
				"Command blocked by safety guard (class %s: approval unavailable)", name), false
		}
		return fmt.Sprintf(
			"Command requires approval (class %s, id %s). It was NOT executed. "+
				"Tell the user about it and ask them to send /approve %s within 10 minutes, "+
				"then run the exact same command again.", name, id, id), false
	default:
		return fmt.Sprintf("Command blocked by safety guard (class %s: dangerous)", name), false
	}
}
