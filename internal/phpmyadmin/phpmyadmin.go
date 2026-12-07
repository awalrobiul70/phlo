package phpmyadmin

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Installed reports whether index.php is in dir.
func Installed(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "index.php"))
	return err == nil && !info.IsDir()
}

// Secret reads a saved blowfish secret or creates one.
func Secret(path string) (string, error) {
	if body, err := os.ReadFile(path); err == nil {
		text := strings.TrimSpace(string(body))
		if len(text) >= 32 && !strings.ContainsAny(text, "'\\\n\r") {
			return text, nil
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	text := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
		return "", err
	}
	return text, nil
}

// Config is a config.inc.php that signs in as root with an empty password.
// custom is the user's config/custom/phpmyadmin.inc.php (PHP statements without <?php), added last so it wins.
func Config(secret, temp string, port int, custom string) string {
	temp = filepath.ToSlash(temp)
	var b strings.Builder
	b.WriteString("<?php\n")
	fmt.Fprintf(&b, "$cfg['blowfish_secret'] = '%s';\n", secret)
	b.WriteString("$i = 1;\n")
	b.WriteString("$cfg['Servers'][$i]['auth_type'] = 'config';\n")
	b.WriteString("$cfg['Servers'][$i]['host'] = '127.0.0.1';\n")
	fmt.Fprintf(&b, "$cfg['Servers'][$i]['port'] = '%d';\n", port)
	b.WriteString("$cfg['Servers'][$i]['user'] = 'root';\n")
	b.WriteString("$cfg['Servers'][$i]['password'] = '';\n")
	b.WriteString("$cfg['Servers'][$i]['AllowNoPassword'] = true;\n")
	fmt.Fprintf(&b, "$cfg['TempDir'] = '%s';\n", temp)
	if strings.TrimSpace(custom) != "" {
		b.WriteString("\n// Custom settings from config/custom/phpmyadmin.inc.php\n")
		b.WriteString(strings.TrimRight(strings.ReplaceAll(custom, "\r\n", "\n"), "\n") + "\n")
	}
	return b.String()
}

// protected are the settings Phlo writes itself, with where to change them instead.
var protected = map[string]string{
	"blowfish_secret": "Phlo keeps one secret in var/phpmyadmin",
	"servers":         "Phlo signs in to its own MariaDB as root; change the MariaDB port in Settings",
	"tempdir":         "Phlo keeps phpMyAdmin's cache under var/phpmyadmin",
}

var settingRe = regexp.MustCompile(`(?i)\$cfg\s*\[\s*['"]([A-Za-z0-9_]+)['"]\s*\]`)

// CheckCustom refuses custom lines that change what Phlo manages. The file holds PHP statements such as
// $cfg['MaxTableList'] = 500; without an opening <?php tag.
func CheckCustom(text string) error {
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		lower := strings.ToLower(trim)
		if strings.Contains(lower, "<?") || strings.Contains(lower, "?>") {
			return fmt.Errorf("line %d: leave out <?php and ?>. Phlo adds them", n+1)
		}
		for _, match := range settingRe.FindAllStringSubmatch(trim, -1) {
			if why, ok := protected[strings.ToLower(match[1])]; ok {
				return fmt.Errorf("line %d: Phlo sets $cfg['%s'] itself (%s)", n+1, match[1], why)
			}
		}
	}
	return nil
}

// WriteConfig stores config.inc.php beside the phpMyAdmin files.
func WriteConfig(dir, secret, temp string, port int, custom string) error {
	if err := os.MkdirAll(temp, 0o755); err != nil {
		return err
	}
	body := Config(secret, temp, port, custom)
	if err := os.WriteFile(filepath.Join(dir, "config.inc.php"), []byte(body), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, UserINI), []byte(UserINIBody), 0o644)
}

// UserINI is read by php-cgi and php-fpm for every script under phpMyAdmin. php-cgi ignores the
// PHP_VALUE parameter that Nginx can send, so this file is how phpMyAdmin gets its own setting.
const UserINI = ".user.ini"

// UserINIBody leaves E_DEPRECATED and E_STRICT out of phpMyAdmin's error_reporting (E_ALL & ~8192 & ~2048).
// PHP 8.6 deprecates is_integer(), which phpMyAdmin's vendored slim/psr7 still calls. The Deprecated line is
// printed before session_start(), and phpMyAdmin then refuses to sign in. Project sites keep E_ALL.
const UserINIBody = "; Written by Phlo on every start.\nerror_reporting=22527\n"
