package ai

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/settings"
)

func providerBase(id string, c settings.Config) string {
	if settings.EditableBaseURL(id) && c.BaseURL != "" {
		return strings.TrimSpace(c.BaseURL)
	}
	return endpoints[id].base
}

// ServerAddress is suitable for display and never includes URL credentials or query values.
func ServerAddress(id string, c settings.Config) string {
	u, err := url.Parse(canonicalURL(providerBase(id, c)))
	if err != nil {
		return ""
	}
	u.User = nil
	u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
	return strings.TrimRight(u.String(), "/")
}

// ServerIdentity binds history approval to request routing without disclosing credentials.
func ServerIdentity(id string, c settings.Config) string {
	address := ServerAddress(id, c)
	u, err := url.Parse(providerBase(id, c))
	if err != nil || u.User == nil && u.RawQuery == "" {
		return address
	}
	userinfo := ""
	if u.User != nil {
		userinfo = u.User.String()
	}
	digest := sha256.Sum256([]byte(userinfo + "\n" + u.RawQuery))
	return fmt.Sprintf("%s#%x", address, digest)
}

// endpointPath appends or replaces an escaped path suffix without moving the query or fragment into it.
func endpointPath(base, remove, suffix string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	escaped := strings.TrimRight(strings.TrimSuffix(u.EscapedPath(), remove), "/")
	path, query, _ := strings.Cut(suffix, "?")
	u.RawPath = escaped + path
	u.Path, err = url.PathUnescape(u.RawPath)
	if err != nil {
		return ""
	}
	if query != "" {
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += query
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String()
}
