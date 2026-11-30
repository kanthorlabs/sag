package awssso

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
)

var ErrSSOExpired = errors.New("aws sso session expired")

type SSOEndpointOptions struct {
	SSOBaseEndpoint     string
	SSOOIDCBaseEndpoint string
}

type Provider struct {
	secret SSOSecret
	scrub  func(string)
	endpts SSOEndpointOptions

	mu            sync.Mutex
	accessTok     string
	refreshTok    string
	tokExpiry     time.Time
	regExpiry     time.Time
	cachedKey     string
	cachedSecret  string
	cachedToken   string
	credExpiry    time.Time
	tokenObserver func(SSOSecret)
}

func NewProvider(s SSOSecret, scrub func(string), endpts SSOEndpointOptions) *Provider {
	if scrub == nil {
		scrub = func(string) {}
	}
	p := &Provider{
		secret:     s,
		scrub:      scrub,
		endpts:     endpts,
		accessTok:  s.AccessToken,
		refreshTok: s.RefreshToken,
	}
	scrub(s.AccessToken)
	if s.RefreshToken != "" {
		scrub(s.RefreshToken)
	}
	if s.ClientSecret != "" {
		scrub(s.ClientSecret)
	}
	if s.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, s.ExpiresAt); err == nil {
			p.tokExpiry = t
		}
	}
	if s.RegistrationExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, s.RegistrationExpiresAt); err == nil {
			p.regExpiry = t
		}
	}
	return p
}

func (p *Provider) SetTokenObserver(fn func(SSOSecret)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokenObserver = fn
}

func (p *Provider) GetRoleCredentials(ctx context.Context) (accessKeyId, secretAccessKey, sessionToken string, err error) {
	p.mu.Lock()
	var notify func()
	defer func() {
		p.mu.Unlock()
		if notify != nil {
			notify()
		}
	}()

	if p.cachedKey != "" && time.Until(p.credExpiry) > 5*time.Minute {
		return p.cachedKey, p.cachedSecret, p.cachedToken, nil
	}

	tok, renewed, err := p.accessToken(ctx)
	if err != nil {
		return "", "", "", err
	}

	client := ssoClient(p.secret.Region, p.endpts.SSOBaseEndpoint)
	out, err := client.GetRoleCredentials(ctx, &sso.GetRoleCredentialsInput{
		AccessToken: aws.String(tok),
		AccountId:   aws.String(p.secret.AccountId),
		RoleName:    aws.String(p.secret.RoleName),
	})
	if err != nil {
		if isAuthError(err) {
			return "", "", "", ErrSSOExpired
		}
		return "", "", "", fmt.Errorf("sso: get role credentials: %w", err)
	}
	if out.RoleCredentials == nil {
		return "", "", "", fmt.Errorf("sso: empty role credentials")
	}

	key := aws.ToString(out.RoleCredentials.AccessKeyId)
	sec := aws.ToString(out.RoleCredentials.SecretAccessKey)
	sessTok := aws.ToString(out.RoleCredentials.SessionToken)

	p.scrub(key)
	p.scrub(sec)
	p.scrub(sessTok)

	expiry := time.Now().Add(time.Hour)
	if out.RoleCredentials.Expiration != 0 {
		expiry = time.UnixMilli(out.RoleCredentials.Expiration)
	}
	p.cachedKey = key
	p.cachedSecret = sec
	p.cachedToken = sessTok
	p.credExpiry = expiry

	if renewed && p.tokenObserver != nil {
		obs := p.tokenObserver
		doc := p.documentLocked()
		notify = func() { obs(doc) }
	}

	return key, sec, sessTok, nil
}

func (p *Provider) accessToken(ctx context.Context) (string, bool, error) {
	if time.Until(p.tokExpiry) > 5*time.Minute {
		return p.accessTok, false, nil
	}

	if p.refreshTok == "" || (!p.regExpiry.IsZero() && time.Now().After(p.regExpiry)) {
		return "", false, ErrSSOExpired
	}

	client := ssooidcClient(p.secret.Region, p.endpts.SSOOIDCBaseEndpoint)
	out, err := client.CreateToken(ctx, &ssooidc.CreateTokenInput{
		ClientId:     aws.String(p.secret.ClientId),
		ClientSecret: aws.String(p.secret.ClientSecret),
		GrantType:    aws.String("refresh_token"),
		RefreshToken: aws.String(p.refreshTok),
	})
	if err != nil {
		if isAuthError(err) {
			return "", false, ErrSSOExpired
		}
		return "", false, fmt.Errorf("sso oidc: create token: %w", err)
	}

	newTok := aws.ToString(out.AccessToken)
	p.scrub(newTok)
	p.accessTok = newTok

	exp := time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
	p.tokExpiry = exp

	if out.RefreshToken != nil {
		newRefresh := aws.ToString(out.RefreshToken)
		p.scrub(newRefresh)
		p.refreshTok = newRefresh
	}

	return newTok, true, nil
}

func (p *Provider) IdentityKey() [4]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return [4]string{p.secret.AccountId, p.secret.RoleName, p.secret.Region, p.secret.StartUrl}
}

func (p *Provider) ReplaceSecret(sec SSOSecret, scrub func(string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.secret = sec
	p.accessTok = sec.AccessToken
	p.refreshTok = sec.RefreshToken
	p.cachedKey = ""
	p.cachedSecret = ""
	p.cachedToken = ""
	p.credExpiry = time.Time{}
	scrub(sec.AccessToken)
	if sec.RefreshToken != "" {
		scrub(sec.RefreshToken)
	}
	if sec.ClientSecret != "" {
		scrub(sec.ClientSecret)
	}
	if sec.ExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, sec.ExpiresAt); err == nil {
			p.tokExpiry = t
		}
	} else {
		p.tokExpiry = time.Time{}
	}
	if sec.RegistrationExpiresAt != "" {
		if t, err := time.Parse(time.RFC3339, sec.RegistrationExpiresAt); err == nil {
			p.regExpiry = t
		}
	} else {
		p.regExpiry = time.Time{}
	}
}

type Deadlines struct {
	AccessToken        time.Time
	RoleCredentials    time.Time
	ClientRegistration time.Time
}

func (p *Provider) Deadlines() Deadlines {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Deadlines{
		AccessToken:        p.tokExpiry,
		RoleCredentials:    p.credExpiry,
		ClientRegistration: p.regExpiry,
	}
}

func (p *Provider) Renew(ctx context.Context, force bool) (tokenRenewed bool, err error) {
	p.mu.Lock()
	var notify func()
	defer func() {
		p.mu.Unlock()
		if notify != nil {
			notify()
		}
	}()

	needToken := force || time.Until(p.tokExpiry) < 10*time.Minute
	if needToken {
		if p.refreshTok == "" || (!p.regExpiry.IsZero() && time.Now().After(p.regExpiry)) {
			return false, ErrSSOExpired
		}
		oidcClient := ssooidcClient(p.secret.Region, p.endpts.SSOOIDCBaseEndpoint)
		ctOut, ctErr := oidcClient.CreateToken(ctx, &ssooidc.CreateTokenInput{
			ClientId:     aws.String(p.secret.ClientId),
			ClientSecret: aws.String(p.secret.ClientSecret),
			GrantType:    aws.String("refresh_token"),
			RefreshToken: aws.String(p.refreshTok),
		})
		if ctErr != nil {
			if isAuthError(ctErr) {
				return false, ErrSSOExpired
			}
			return false, fmt.Errorf("sso oidc: create token: %w", ctErr)
		}
		newTok := aws.ToString(ctOut.AccessToken)
		p.scrub(newTok)
		p.accessTok = newTok
		p.tokExpiry = time.Now().Add(time.Duration(ctOut.ExpiresIn) * time.Second)
		if ctOut.RefreshToken != nil {
			newRefresh := aws.ToString(ctOut.RefreshToken)
			p.scrub(newRefresh)
			p.refreshTok = newRefresh
		}
		tokenRenewed = true
		if p.tokenObserver != nil {
			obs := p.tokenObserver
			doc := p.documentLocked()
			notify = func() { obs(doc) }
		}
	}

	needCreds := force || p.cachedKey == "" || time.Until(p.credExpiry) < 10*time.Minute
	if needCreds {
		ssoC := ssoClient(p.secret.Region, p.endpts.SSOBaseEndpoint)
		rcOut, rcErr := ssoC.GetRoleCredentials(ctx, &sso.GetRoleCredentialsInput{
			AccessToken: aws.String(p.accessTok),
			AccountId:   aws.String(p.secret.AccountId),
			RoleName:    aws.String(p.secret.RoleName),
		})
		if rcErr != nil {
			if isAuthError(rcErr) {
				return tokenRenewed, ErrSSOExpired
			}
			return tokenRenewed, fmt.Errorf("sso: get role credentials: %w", rcErr)
		}
		if rcOut.RoleCredentials == nil {
			return tokenRenewed, fmt.Errorf("sso: empty role credentials")
		}
		key := aws.ToString(rcOut.RoleCredentials.AccessKeyId)
		sec := aws.ToString(rcOut.RoleCredentials.SecretAccessKey)
		sessTok := aws.ToString(rcOut.RoleCredentials.SessionToken)
		p.scrub(key)
		p.scrub(sec)
		p.scrub(sessTok)
		credExp := time.Now().Add(time.Hour)
		if rcOut.RoleCredentials.Expiration != 0 {
			credExp = time.UnixMilli(rcOut.RoleCredentials.Expiration)
		}
		p.cachedKey = key
		p.cachedSecret = sec
		p.cachedToken = sessTok
		p.credExpiry = credExp
	}

	return tokenRenewed, nil
}

func (p *Provider) documentLocked() SSOSecret {
	doc := p.secret
	doc.AccessToken = p.accessTok
	doc.RefreshToken = p.refreshTok
	if !p.tokExpiry.IsZero() {
		doc.ExpiresAt = p.tokExpiry.UTC().Format(time.RFC3339)
	}
	return doc
}

func (p *Provider) Document() SSOSecret {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.documentLocked()
}

func isAuthError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "403") ||
		strings.Contains(msg, "401") ||
		strings.Contains(msg, "UnauthorizedException") ||
		strings.Contains(msg, "AccessDeniedException") ||
		strings.Contains(msg, "InvalidClientException") ||
		strings.Contains(msg, "ExpiredTokenException") ||
		strings.Contains(msg, "InvalidGrantException") ||
		strings.Contains(msg, "ExpiredGrantException") ||
		strings.Contains(msg, "AuthorizationPendingException")
}

func ssoClient(region, baseEndpoint string) *sso.Client {
	opts := sso.Options{Region: region}
	if baseEndpoint == "" {
		baseEndpoint = os.Getenv("AWS_ENDPOINT_URL_SSO")
	}
	if baseEndpoint != "" {
		opts.BaseEndpoint = aws.String(baseEndpoint)
	}
	return sso.New(opts)
}

func ssooidcClient(region, baseEndpoint string) *ssooidc.Client {
	opts := ssooidc.Options{Region: region}
	if baseEndpoint == "" {
		baseEndpoint = os.Getenv("AWS_ENDPOINT_URL_SSO_OIDC")
	}
	if baseEndpoint != "" {
		opts.BaseEndpoint = aws.String(baseEndpoint)
	}
	return ssooidc.New(opts)
}
