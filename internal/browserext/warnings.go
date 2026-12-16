package browserext

import (
	"encoding/json"
	"sort"
	"strings"
)

const allSitesWarning = "Read and change all your data on all websites"

// apiWarnings are Chrome's install warnings for its API permissions, in the order it lists them.
var apiWarnings = []struct {
	perms []string
	text  string
}{
	{[]string{"debugger"}, "Access the page debugger backend"},
	{[]string{"history"}, "Read and change your browsing history on all your signed-in devices"},
	{[]string{"tabs", "webNavigation"}, "Read your browsing history"},
	{[]string{"bookmarks"}, "Read and change your bookmarks"},
	{[]string{"clipboardRead"}, "Read data you copy and paste"},
	{[]string{"clipboardWrite"}, "Modify data you copy and paste"},
	{[]string{"downloads"}, "Manage your downloads"},
	{[]string{"geolocation"}, "Detect your physical location"},
	{[]string{"management"}, "Manage your apps, extensions, and themes"},
	{[]string{"nativeMessaging"}, "Communicate with cooperating native applications"},
	{[]string{"notifications"}, "Display notifications"},
	{[]string{"privacy"}, "Change your privacy-related settings"},
	{[]string{"declarativeNetRequest", "declarativeNetRequestWithHostAccess"}, "Block content on any page"},
}

// Warnings says what an extension can do, in Chrome's words, for the dialog that confirms installing it.
// Optional permissions are left out: the extension asks for those later.
func Warnings(manifestJSON []byte) []string {
	m, err := parseManifest(manifestJSON)
	if err != nil {
		return nil
	}
	strs := func(raw json.RawMessage) []string {
		var items []json.RawMessage
		_ = json.Unmarshal(raw, &items)
		var out []string
		for _, it := range items {
			var s string
			if json.Unmarshal(it, &s) == nil {
				out = append(out, s)
			}
		}
		return out
	}
	perms := strs(m["permissions"])
	patterns := strs(m["host_permissions"])
	var scripts []struct {
		Matches []string `json:"matches"`
	}
	_ = json.Unmarshal(m["content_scripts"], &scripts)
	for _, cs := range scripts {
		patterns = append(patterns, cs.Matches...)
	}

	api := map[string]bool{}
	for _, p := range perms {
		if p == "<all_urls>" || strings.Contains(p, "://") {
			patterns = append(patterns, p) // Manifest V2 lists hosts among its permissions
		} else {
			api[p] = true
		}
	}

	allHosts := api["proxy"]
	hostSet := map[string]bool{}
	for _, p := range patterns {
		host, all, ok := patternHost(p)
		switch {
		case !ok:
		case all:
			allHosts = true
		default:
			hostSet[host] = true
		}
	}

	var out []string
	switch {
	case allHosts:
		out = append(out, allSitesWarning)
	case len(hostSet) > 0:
		hosts := make([]string, 0, len(hostSet))
		for h := range hostSet {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		switch len(hosts) {
		case 1:
			out = append(out, "Read and change your data on "+hosts[0])
		case 2:
			out = append(out, "Read and change your data on "+hosts[0]+" and "+hosts[1])
		case 3:
			out = append(out, "Read and change your data on "+hosts[0]+", "+hosts[1]+", and "+hosts[2])
		default:
			out = append(out, "Read and change your data on a number of websites")
		}
	}
	for _, w := range apiWarnings {
		// Chrome's history warning covers reading it.
		if w.perms[0] == "tabs" && api["history"] {
			continue
		}
		for _, p := range w.perms {
			if api[p] {
				out = append(out, w.text)
				break
			}
		}
	}
	return out
}

// patternHost reads a match pattern's host: all is true when it matches every site; ok is false for ones
// that don't reach websites (file:, chrome-extension:).
func patternHost(p string) (host string, all, ok bool) {
	if p == "<all_urls>" {
		return "", true, true
	}
	scheme, rest, found := strings.Cut(p, "://")
	if !found {
		return "", false, false
	}
	switch scheme {
	case "*", "http", "https", "ws", "wss", "ftp":
	default:
		return "", false, false
	}
	host, _, _ = strings.Cut(rest, "/")
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	switch {
	case host == "" || host == "*":
		return "", true, true
	case strings.HasPrefix(host, "*."):
		return "all " + host[2:] + " sites", false, true
	}
	return host, false, true
}
