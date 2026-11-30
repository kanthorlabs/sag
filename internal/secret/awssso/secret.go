package awssso

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type SSOSecret struct {
	AccessToken           string `json:"accessToken"`
	ExpiresAt             string `json:"expiresAt"`
	RefreshToken          string `json:"refreshToken,omitempty"`
	ClientId              string `json:"clientId,omitempty"`
	ClientSecret          string `json:"clientSecret,omitempty"`
	RegistrationExpiresAt string `json:"registrationExpiresAt,omitempty"`
	Region                string `json:"region"`
	StartUrl              string `json:"startUrl"`
	AccountId             string `json:"accountId"`
	RoleName              string `json:"roleName"`
}

type iniSection struct {
	kind string
	name string
	kv   map[string]string
}

func scanINISections(configPath string) ([]iniSection, error) {
	f, err := os.Open(configPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var sections []iniSection
	var cur *iniSection
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inner := line[1 : len(line)-1]
			var kind, name string
			switch {
			case strings.HasPrefix(inner, "profile "):
				kind = "profile"
				name = strings.TrimSpace(inner[len("profile "):])
			case strings.HasPrefix(inner, "sso-session "):
				kind = "sso-session"
				name = strings.TrimSpace(inner[len("sso-session "):])
			case inner == "default":
				kind = "profile"
				name = "default"
			default:
				kind = inner
				name = ""
			}
			sections = append(sections, iniSection{kind: kind, name: name, kv: map[string]string{}})
			cur = &sections[len(sections)-1]
			continue
		}
		if cur == nil {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			cur.kv[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read aws config: %w", err)
	}
	return sections, nil
}

func ParseAWSConfig(configPath, profile string) (map[string]string, error) {
	sections, err := scanINISections(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("aws profile not found: %s", profile)
		}
		return nil, fmt.Errorf("open aws config: %w", err)
	}
	for _, s := range sections {
		if s.kind == "profile" && s.name == profile {
			return s.kv, nil
		}
	}
	return nil, fmt.Errorf("aws profile not found: %s", profile)
}

func ListSSOProfiles(configPath string) ([]string, error) {
	sections, err := scanINISections(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open aws config: %w", err)
	}

	ssoSessions := map[string]bool{}
	for _, s := range sections {
		if s.kind == "sso-session" {
			ssoSessions[s.name] = true
		}
	}

	var profiles []string
	for _, s := range sections {
		if s.kind != "profile" {
			continue
		}
		if s.kv["sso_start_url"] != "" || (s.kv["sso_session"] != "" && ssoSessions[s.kv["sso_session"]]) {
			profiles = append(profiles, s.name)
		}
	}
	return profiles, nil
}

func cacheKey(startUrl, ssoSession string) string {
	key := startUrl
	if ssoSession != "" {
		key = ssoSession
	}
	sum := sha1.Sum([]byte(key))
	return hex.EncodeToString(sum[:])
}

type cachedTokenFile struct {
	AccessToken           string `json:"accessToken"`
	ExpiresAt             string `json:"expiresAt"`
	RefreshToken          string `json:"refreshToken,omitempty"`
	ClientId              string `json:"clientId,omitempty"`
	ClientSecret          string `json:"clientSecret,omitempty"`
	RegistrationExpiresAt string `json:"registrationExpiresAt,omitempty"`
	Region                string `json:"region,omitempty"`
	StartUrl              string `json:"startUrl,omitempty"`
	SsoSession            string `json:"sso_session,omitempty"`
}

func FindCachedToken(cacheDir, startUrl, ssoSession string) (SSOSecret, bool) {
	target := cacheKey(startUrl, ssoSession)
	name := target + ".json"
	data, err := os.ReadFile(filepath.Join(cacheDir, name))
	if err != nil {
		if !os.IsNotExist(err) {
			_ = filepath.WalkDir(cacheDir, func(path string, d fs.DirEntry, err error) error {
				return fs.SkipAll
			})
		}
		return SSOSecret{}, false
	}
	var tok cachedTokenFile
	if err := json.Unmarshal(data, &tok); err != nil {
		return SSOSecret{}, false
	}
	if tok.AccessToken == "" {
		return SSOSecret{}, false
	}
	out := SSOSecret{
		AccessToken:           tok.AccessToken,
		ExpiresAt:             tok.ExpiresAt,
		RefreshToken:          tok.RefreshToken,
		ClientId:              tok.ClientId,
		ClientSecret:          tok.ClientSecret,
		RegistrationExpiresAt: tok.RegistrationExpiresAt,
		Region:                tok.Region,
		StartUrl:              tok.StartUrl,
	}
	return out, true
}

func TokenExpired(expiresAt string) bool {
	if expiresAt == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return true
	}
	return time.Until(t) < 5*time.Minute
}

func BuildSecret(profile map[string]string, token SSOSecret) SSOSecret {
	token.AccountId = profile["sso_account_id"]
	token.RoleName = profile["sso_role_name"]
	if token.Region == "" {
		token.Region = profile["sso_region"]
	}
	if token.StartUrl == "" {
		token.StartUrl = profile["sso_start_url"]
	}
	return token
}
