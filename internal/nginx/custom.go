package nginx

import (
	"fmt"
	"strings"
)

// protected are the top-level directives Phlo writes itself, with where to change them instead.
var protected = map[string]string{
	"listen":                        "change the ports in Settings, Web server",
	"server_name":                   "project names come from the project folders",
	"server":                        "project sites come from the project folders",
	"location":                      "it belongs inside a server block, and Phlo writes those",
	"root":                          "each site's document root comes from its project folder",
	"alias":                         "it belongs inside a server block, and Phlo writes those",
	"pid":                           "Phlo uses that file to stop Nginx",
	"error_log":                     "each project has its own log under var/log/sites",
	"access_log":                    "Phlo writes var/log/nginx.access.log",
	"daemon":                        "Phlo runs Nginx in the foreground",
	"master_process":                "Phlo runs Nginx in the foreground",
	"worker_processes":              "Phlo sets it",
	"events":                        "Phlo sets it",
	"http":                          "this file is already inside http",
	"user":                          "Phlo sets it",
	"include":                       "put the settings in this file",
	"load_module":                   "Phlo does not load extra modules",
	"types":                         "Phlo sets the MIME types",
	"default_type":                  "Phlo sets it",
	"charset":                       "Phlo sets it",
	"sendfile":                      "Phlo sets it",
	"server_names_hash_bucket_size": "Phlo sets it to 128 for long project names",
	"ssl_certificate":               "Phlo makes the certificate in var/ssl",
	"ssl_certificate_key":           "Phlo makes the certificate in var/ssl",
	"client_body_temp_path":         "Phlo keeps Nginx's temporary files under var/nginx",
	"proxy_temp_path":               "Phlo keeps Nginx's temporary files under var/nginx",
	"fastcgi_temp_path":             "Phlo keeps Nginx's temporary files under var/nginx",
	"uwsgi_temp_path":               "Phlo keeps Nginx's temporary files under var/nginx",
	"scgi_temp_path":                "Phlo keeps Nginx's temporary files under var/nginx",
}

// CheckCustom refuses custom lines that would change what Phlo manages. The file is written inside http.
// Nginx itself checks the rest with nginx -t before Phlo keeps the file.
func CheckCustom(text string) error {
	depth := 0
	line := 1
	word := strings.Builder{}
	start := true // the next word is the first word of a statement
	var quote rune
	comment := false
	flush := func() error {
		name := strings.ToLower(word.String())
		word.Reset()
		if name == "" || !start {
			return nil
		}
		start = false
		if depth > 0 {
			return nil
		}
		if why, ok := protected[name]; ok {
			return fmt.Errorf("line %d: Phlo sets %s itself (%s)", line, name, why)
		}
		return nil
	}
	for _, r := range strings.ReplaceAll(text, "\r\n", "\n") {
		switch {
		case comment:
			if r == '\n' {
				comment = false
				line++
			}
			continue
		case quote != 0:
			if r == quote {
				quote = 0
			}
			if r == '\n' {
				line++
			}
			continue
		}
		switch r {
		case '#':
			if err := flush(); err != nil {
				return err
			}
			comment = true
		case '"', '\'':
			if err := flush(); err != nil {
				return err
			}
			start = false
			quote = r
		case ';':
			if err := flush(); err != nil {
				return err
			}
			start = true
		case '{':
			if err := flush(); err != nil {
				return err
			}
			depth++
			start = true
		case '}':
			if err := flush(); err != nil {
				return err
			}
			if depth == 0 {
				return fmt.Errorf("line %d: } has no matching {", line)
			}
			depth--
			start = true
		case ' ', '\t', '\r', '\n':
			if err := flush(); err != nil {
				return err
			}
			if r == '\n' {
				line++
			}
		default:
			word.WriteRune(r)
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if quote != 0 {
		return fmt.Errorf("a quote is not closed")
	}
	if depth != 0 {
		return fmt.Errorf("a { is not closed")
	}
	return nil
}
