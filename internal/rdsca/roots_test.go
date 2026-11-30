package rdsca

import (
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

func TestRegionOfHost(t *testing.T) {
	cases := []struct {
		host   string
		region string
		ok     bool
	}{
		{"mydb.abcdefghijkl.eu-west-1.rds.amazonaws.com", "eu-west-1", true},
		{"mycluster.cluster-abcdefghijkl.us-east-1.rds.amazonaws.com", "us-east-1", true},
		{"mycluster.cluster-ro-abcdefghijkl.ap-southeast-2.rds.amazonaws.com", "ap-southeast-2", true},
		{"myproxy.proxy-abcdefghijkl.eu-central-1.rds.amazonaws.com", "eu-central-1", true},
		{"MyDB.ABCDEFGHIJKL.EU-WEST-1.RDS.AMAZONAWS.COM.", "eu-west-1", true},
		{"db.example.com", "", false},
		{"rds.amazonaws.com", "", false},
		{"eu-west-1.rds.amazonaws.com", "", false},
		{"mydb.abcdefghijkl.eu-west-1.rds.amazonaws.com.attacker.example", "", false},
		{"mydb.abcdefghijkl.eu-west-1.evilrds.amazonaws.com", "", false},
		{"mydb..eu-west-1.rds.amazonaws.com", "", false},
		{"mydb.abcdefghijkl.notaregion.rds.amazonaws.com", "", false},
		{"10.0.0.5", "", false},
		{"attacker.rds.amazonaws.com.eu-west-1", "", false},
	}
	for _, c := range cases {
		region, ok := RegionOfHost(c.host)
		if region != c.region || ok != c.ok {
			t.Errorf("RegionOfHost(%q) = %q, %v; want %q, %v", c.host, region, ok, c.region, c.ok)
		}
	}
}

func rootNames(t *testing.T, bundle []byte) []string {
	t.Helper()
	var names []string
	for {
		var block *pem.Block
		block, bundle = pem.Decode(bundle)
		if block == nil {
			return names
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, cert.Subject.CommonName)
	}
}

func TestRootsForRegionSelectsOnlyThatRegion(t *testing.T) {
	bundle, ok := RootsForRegion("eu-west-1", time.Now())
	if !ok {
		t.Fatal("RootsForRegion(eu-west-1) found no root")
	}
	names := rootNames(t, bundle)
	want := []string{
		"Amazon RDS eu-west-1 Root CA ECC384 G1",
		"Amazon RDS eu-west-1 Root CA RSA2048 G1",
		"Amazon RDS eu-west-1 Root CA RSA4096 G1",
	}
	if len(names) != len(want) {
		t.Fatalf("roots = %v; want %v", names, want)
	}
	for _, w := range want {
		found := false
		for _, n := range names {
			found = found || n == w
		}
		if !found {
			t.Errorf("roots = %v; want %q", names, w)
		}
	}
}

func TestRootsForRegionExcludesBetaAndPreviewRoots(t *testing.T) {
	for _, region := range []string{"us-east-1", "us-east-2"} {
		bundle, ok := RootsForRegion(region, time.Now())
		if !ok {
			t.Fatalf("RootsForRegion(%s) found no root", region)
		}
		for _, n := range rootNames(t, bundle) {
			if strings.Contains(n, "Beta") || strings.Contains(n, "Preview") {
				t.Errorf("RootsForRegion(%s) holds %q", region, n)
			}
		}
	}
}

func TestRootsForRegionUnknownRegion(t *testing.T) {
	if _, ok := RootsForRegion("xx-nowhere-9", time.Now()); ok {
		t.Fatal("RootsForRegion(xx-nowhere-9) found a root")
	}
}

func TestRootsForRegionSkipsExpiredRoots(t *testing.T) {
	if _, ok := RootsForRegion("eu-west-1", time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("RootsForRegion found a root that is valid in 2200")
	}
}

func TestEmbeddedBundleCoversCommonRegionsForOneYear(t *testing.T) {
	inOneYear := time.Now().AddDate(1, 0, 0)
	for _, region := range []string{"us-east-1", "us-east-2", "us-west-2", "eu-west-1", "eu-central-1", "ap-southeast-1", "ap-northeast-1"} {
		if _, ok := RootsForRegion(region, inOneYear); !ok {
			t.Errorf("embedded bundle has no root for %s that is valid one year from now; run make rds-ca", region)
		}
	}
}
