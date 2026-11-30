package rdsca

import (
	"bytes"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"regexp"
	"strings"
	"time"
)

//go:embed amazon-rds-global-bundle.pem
var globalBundle []byte

const endpointSuffix = ".rds.amazonaws.com"

var regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)

func RegionOfHost(host string) (string, bool) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !strings.HasSuffix(host, endpointSuffix) {
		return "", false
	}
	labels := strings.Split(strings.TrimSuffix(host, endpointSuffix), ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, label := range labels {
		if label == "" {
			return "", false
		}
	}
	region := labels[len(labels)-1]
	if !regionPattern.MatchString(region) {
		return "", false
	}
	return region, true
}

func RootsForRegion(region string, now time.Time) ([]byte, bool) {
	prefix := "Amazon RDS " + region + " Root CA "
	var out bytes.Buffer
	rest := globalBundle
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		if !strings.HasPrefix(cert.Subject.CommonName, prefix) || !cert.IsCA {
			continue
		}
		if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
			continue
		}
		if err := pem.Encode(&out, block); err != nil {
			return nil, false
		}
	}
	if out.Len() == 0 {
		return nil, false
	}
	return out.Bytes(), true
}
