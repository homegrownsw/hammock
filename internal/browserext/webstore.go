package browserext

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const updateEndpoint = "https://clients2.google.com/service/update2/crx"

// maxFetchBytes caps a download: the Web Store's own limit for an extension is well under it.
const maxFetchBytes = 50 << 20

// ParseWebStoreRef takes an extension id, or the link to its Chrome Web Store page, and returns the id.
func ParseWebStoreRef(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if isID(s) {
		return s, true
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	segs := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	switch strings.ToLower(u.Hostname()) {
	case "chromewebstore.google.com":
		if len(segs) < 2 || segs[0] != "detail" {
			return "", false
		}
		segs = segs[1:]
	case "chrome.google.com":
		if len(segs) < 3 || segs[0] != "webstore" || segs[1] != "detail" {
			return "", false
		}
		segs = segs[2:]
	default:
		return "", false
	}
	if id := strings.ToLower(segs[len(segs)-1]); isID(id) {
		return id, true
	}
	return "", false
}

// DownloadURL is where the Web Store serves an extension's current CRX3.
func DownloadURL(id, chromeVersion string) string {
	return updateEndpoint + "?response=redirect&prodversion=" + url.QueryEscape(chromeVersion) +
		"&acceptformat=crx3&x=" + url.QueryEscape("id="+id+"&uc")
}

// UpdateCheckURL asks the Web Store whether there's a newer version than the one installed.
func UpdateCheckURL(id, version, chromeVersion string) string {
	return updateEndpoint + "?prodversion=" + url.QueryEscape(chromeVersion) +
		"&acceptformat=crx3&x=" + url.QueryEscape("id="+id+"&v="+version+"&uc")
}

// ParseUpdateCheck reads the Web Store's answer to UpdateCheckURL: the new version and where to download it,
// or "" when there's no update.
func ParseUpdateCheck(xmlBody []byte, id string) (version, codebase string, err error) {
	var resp struct {
		Apps []struct {
			AppID       string `xml:"appid,attr"`
			Status      string `xml:"status,attr"`
			UpdateCheck struct {
				Status   string `xml:"status,attr"`
				Codebase string `xml:"codebase,attr"`
				Version  string `xml:"version,attr"`
			} `xml:"updatecheck"`
		} `xml:"app"`
	}
	if err := xml.Unmarshal(xmlBody, &resp); err != nil {
		return "", "", fmt.Errorf("update check: %w", err)
	}
	for _, app := range resp.Apps {
		if app.AppID != id {
			continue
		}
		if app.Status != "ok" {
			return "", "", fmt.Errorf("update check for %s: %s", id, app.Status)
		}
		uc := app.UpdateCheck
		switch uc.Status {
		case "noupdate":
			return "", "", nil
		case "ok":
			if uc.Version == "" || uc.Codebase == "" {
				return "", "", fmt.Errorf("update check for %s: no version or download", id)
			}
			return uc.Version, uc.Codebase, nil
		default:
			return "", "", fmt.Errorf("update check for %s: %s", id, uc.Status)
		}
	}
	return "", "", fmt.Errorf("update check: no answer for %s", id)
}

// Fetch GETs a URL, refusing an error status or a body over 50 MiB.
func Fetch(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	if c == nil {
		c = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Hammock")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s: %s", req.URL.Host, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFetchBytes {
		return nil, errors.New("download is too big to be an extension")
	}
	return body, nil
}
