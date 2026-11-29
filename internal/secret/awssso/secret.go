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

func ParseAWSConfig(configPath, profile string) (map[string]string, error) {
	f, err := os.Open(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("aws profile not found: %s", profile)
		}
		return nil, fmt.Errorf("open aws config: %w", err)
	}
	defer f.Close()

	want := "[profile " + profile + "]"
	if profile == "default" {
		want = "[default]"
	}

	result := map[string]string{}
	inSection := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if inSection {
				break
			}
			if line == want {
				inSection = true
			}
			continue
		}
		if inSection {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				k := strings.TrimSpace(parts[0])
				v := strings.TrimSpace(parts[1])
				result[k] = v
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read aws config: %w", err)
	}
	if !inSection {
		return nil, fmt.Errorf("aws profile not found: %s", profile)
	}
	return result, nil
}

func ListSSOProfiles(configPath string) ([]string, error) {
	f, err := os.Open(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open aws config: %w", err)
	}
	defer f.Close()

	type sectionInfo struct {
		profile    string
		hasSSOURL  bool
		ssoSession string
	}

	var sections []sectionInfo
	var current *sectionInfo
	ssoSessions := map[string]bool{}

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inner := line[1 : len(line)-1]
			if strings.HasPrefix(inner, "profile ") {
				name := strings.TrimSpace(inner[len("profile "):])
				sections = append(sections, sectionInfo{profile: name})
				current = &sections[len(sections)-1]
			} else if strings.HasPrefix(inner, "sso-session ") {
				name := strings.TrimSpace(inner[len("sso-session "):])
				ssoSessions[name] = true
				current = nil
			} else if inner == "default" {
				sections = append(sections, sectionInfo{profile: "default"})
				current = &sections[len(sections)-1]
			} else {
				current = nil
			}
			continue
		}
		if current == nil {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		switch k {
		case "sso_start_url":
			if v != "" {
				current.hasSSOURL = true
			}
		case "sso_session":
			current.ssoSession = v
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read aws config: %w", err)
	}

	var profiles []string
	for _, s := range sections {
		if s.hasSSOURL || (s.ssoSession != "" && ssoSessions[s.ssoSession]) {
			profiles = append(profiles, s.profile)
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
