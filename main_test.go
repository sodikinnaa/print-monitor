package main

import (
	"strings"
	"testing"
)

func TestParseJobs(t *testing.T) {
	out := `office-epson-22         LAPTOP-ABC\ASUS  1474560   Tue 01 Dec 2026 08:02:49 AM WIB
office-epson-9          LAPTOP-XYZ\Budi Santoso  1148928   Fri 27 Nov 2026 11:33:46 AM WIB
too short line
`
	jobs := parseJobs(out, "selesai")
	if len(jobs) != 2 {
		t.Fatalf("want 2 jobs, got %d", len(jobs))
	}
	j := jobs[0]
	if j.ID != 22 || j.Printer != "office-epson" || j.User != `LAPTOP-ABC\ASUS` || j.Size != 1474560 {
		t.Errorf("unexpected job: %+v", j)
	}
	if j.Time == nil || *j.Time != "2026-12-01T08:02:49" {
		t.Errorf("unexpected time: %v", j.Time)
	}
	if jobs[1].User != `LAPTOP-XYZ\Budi Santoso` {
		t.Errorf("user with spaces not parsed: %q", jobs[1].User)
	}
}

func TestIppGroups(t *testing.T) {
	out := `    Get-Printers:
        attributes-charset (charset) = utf-8
        RECEIVED: 394 bytes in response
        status-code = successful-ok (successful-ok)
        printer-name (nameWithoutLanguage) = a
        printer-is-shared (boolean) = true
        -- separator --
        printer-name (nameWithoutLanguage) = b
        printer-info (textWithoutLanguage) = Printer B (lantai 2)
`
	g := ippGroups(out)
	if len(g) != 2 {
		t.Fatalf("want 2 groups, got %d: %v", len(g), g)
	}
	if g[0]["printer-name"] != "a" || g[0]["printer-is-shared"] != "true" {
		t.Errorf("group 0: %v", g[0])
	}
	if g[1]["printer-info"] != "Printer B (lantai 2)" {
		t.Errorf("group 1: %v", g[1])
	}
}

func TestNameValidation(t *testing.T) {
	for name, ok := range map[string]bool{
		"gemari-print": true, "Epson_L3210": true, "hp.lj": true,
		"": false, "with space": false, "-dash": false, "a/b": false, "a#b": false,
	} {
		if reName.MatchString(name) != ok {
			t.Errorf("reName(%q) = %v, want %v", name, !ok, ok)
		}
	}
}

func TestNetURIValidation(t *testing.T) {
	for uri, ok := range map[string]bool{
		"ipp://192.168.1.50/ipp/print": true,
		"socket://10.0.0.5:9100":       true,
		"file:///etc/passwd":           false,
		"ipp://host/ x":                false,
		"-v":                           false,
	} {
		if reNetURI.MatchString(uri) != ok {
			t.Errorf("reNetURI(%q) = %v, want %v", uri, !ok, ok)
		}
	}
}

func TestSimilarDrivers(t *testing.T) {
	driverCache = []Driver{
		{"a.ppd", "EPSON L3250 Series , Epson Inkjet Printer Driver (ESC/P-R) for Linux"},
		{"b.ppd", "EPSON L3150 Series , Epson Inkjet Printer Driver (ESC/P-R) for Linux"},
		{"c.ppd", "EPSON L364 Series , Epson Inkjet Printer Driver (ESC/P-R) for Linux"},
		{"d.ppd", "Canon G2010 Series"},
		{"foomatic:e.ppd", "Epson L3200 Foomatic/epson"},
	}
	driverSet = map[string]bool{}
	defer func() { driverCache, driverSet = nil, nil }()

	if got := searchDrivers("epson l3210", true, 10); len(got) != 0 {
		t.Errorf("exact search should find nothing, got %v", got)
	}
	got := similarDrivers("EPSON L3210 Series", 10)
	if len(got) != 3 {
		t.Fatalf("want 3 similar drivers, got %v", got)
	}
	if got[0].Name != "a.ppd" || got[1].Name != "b.ppd" {
		t.Errorf("wrong order (official closest first): %v", got)
	}
	if got[2].Name != "foomatic:e.ppd" {
		t.Errorf("foomatic should be last: %v", got)
	}
	if !strings.Contains(got[0].Desc, "model mirip") {
		t.Errorf("missing similar marker: %q", got[0].Desc)
	}
}

func TestParseRequestID(t *testing.T) {
	cases := map[string]string{
		"request id is gemari-print-9 (1 file(s))": "gemari-print-9",
		"lp: error - no such printer":              "",
	}
	for in, want := range cases {
		if got := parseRequestID(in); got != want {
			t.Errorf("parseRequestID(%q) = %q, want %q", in, got, want)
		}
	}
}
