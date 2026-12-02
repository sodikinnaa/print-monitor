package main

// Fitur admin: lihat printer terpasang, scan perangkat lokal, setup printer
// baru, atur sharing. Hanya bisa dipakai dari PC ini (loopback) dengan token
// yang disisipkan ke halaman, supaya tidak bisa diubah dari jaringan atau
// dipanggil oleh website lain di browser.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var adminToken = func() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}()

const getPrintersTest = `{
  OPERATION CUPS-Get-Printers
  GROUP operation-attributes-tag
  ATTR charset attributes-charset utf-8
  ATTR naturalLanguage attributes-natural-language en
  ATTR keyword requested-attributes printer-name,printer-info,printer-location,printer-make-and-model,device-uri,printer-is-shared,printer-state,printer-is-accepting-jobs,printer-state-message
}
`

var printersTestFile string

type QueueInfo struct {
	Name      string `json:"name"`
	Info      string `json:"info"`
	Location  string `json:"location"`
	Model     string `json:"model"`
	Device    string `json:"device"`
	Shared    bool   `json:"shared"`
	Accepting bool   `json:"accepting"`
	State     string `json:"state"`
	Message   string `json:"message"`
	Default   bool   `json:"default"`
}

type Device struct {
	URI       string   `json:"uri"`
	Class     string   `json:"class"`
	Info      string   `json:"info"`
	Model     string   `json:"model"`
	DeviceID  string   `json:"deviceId"`
	Location  string   `json:"location"`
	Installed []string `json:"installed"`
	Suggest   []Driver `json:"suggest"`
}

type Driver struct {
	Name string `json:"name"`
	Desc string `json:"desc"`
}

type Address struct {
	Iface string `json:"iface"`
	IP    string `json:"ip"`
	Kind  string `json:"kind"`
}

// ---------- util ----------

func runErr(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return s, errors.New(s)
	}
	return s, nil
}

// ipptool -v mencetak "nama (tipe) = nilai", grup dipisah "-- separator --"
func ippGroups(out string) []map[string]string {
	var groups []map[string]string
	cur := map[string]string{}
	started := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "RECEIVED:") {
			started = true
			continue
		}
		if !started {
			continue
		}
		if line == "-- separator --" {
			groups = append(groups, cur)
			cur = map[string]string{}
			continue
		}
		name, rest, ok := strings.Cut(line, " (")
		if !ok {
			continue
		}
		if _, val, ok := strings.Cut(rest, ") = "); ok {
			cur[name] = val
		}
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups
}

// ---------- printer terpasang ----------

func defaultPrinter() string {
	_, def, _ := strings.Cut(run("lpstat", "-d"), "destination: ")
	return strings.TrimSpace(def)
}

func queues() []QueueInfo {
	def := defaultPrinter()
	var list []QueueInfo
	for _, g := range ippGroups(run("ipptool", "-t", "-v", "ipp://localhost/", printersTestFile)) {
		if g["printer-name"] == "" {
			continue
		}
		list = append(list, QueueInfo{
			Name:      g["printer-name"],
			Info:      g["printer-info"],
			Location:  g["printer-location"],
			Model:     g["printer-make-and-model"],
			Device:    g["device-uri"],
			Shared:    g["printer-is-shared"] == "true",
			Accepting: g["printer-is-accepting-jobs"] == "true",
			State:     g["printer-state"],
			Message:   g["printer-state-message"],
			Default:   g["printer-name"] == def,
		})
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].Default && !list[b].Default })
	return list
}

func sharingEnabled() bool {
	for _, l := range strings.Split(run("cupsctl"), "\n") {
		if strings.TrimSpace(l) == "_share_printers=1" {
			return true
		}
	}
	return false
}

// Alamat yang bisa dipakai perangkat lain untuk terhubung (tanpa docker/bridge).
func addresses() []Address {
	var out []Address
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		n := ifc.Name
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 ||
			strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "veth") ||
			strings.HasPrefix(n, "lxc") || strings.HasPrefix(n, "virbr") || strings.HasPrefix(n, "vmnet") {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			kind := "LAN"
			if strings.HasPrefix(n, "tailscale") {
				kind = "Tailscale"
			} else if strings.HasPrefix(n, "wl") {
				kind = "WiFi"
			}
			out = append(out, Address{n, ipn.IP.String(), kind})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Kind != "Tailscale" && out[b].Kind == "Tailscale" })
	return out
}

// ---------- driver ----------

var (
	driverMu    sync.Mutex
	driverCache []Driver
	driverSet   map[string]bool
)

func drivers() []Driver {
	driverMu.Lock()
	defer driverMu.Unlock()
	if driverCache != nil {
		return driverCache
	}
	set := map[string]bool{}
	var list []Driver
	for _, line := range strings.Split(run("lpinfo", "-m"), "\n") {
		name, desc, ok := strings.Cut(line, " ")
		if !ok || name == "" {
			continue
		}
		list = append(list, Driver{name, desc})
		set[name] = true
	}
	driverCache, driverSet = list, set
	return list
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

func tokens(s string) []string {
	var t []string
	for _, w := range strings.Fields(nonWord.ReplaceAllString(strings.ToLower(s), " ")) {
		if w != "series" && w != "printer" && w != "inc" {
			t = append(t, w)
		}
	}
	return t
}

func scoreDriver(d Driver, toks []string, requireAll bool) int {
	desc := " " + strings.Join(tokens(d.Desc), " ") + " "
	score := 0
	for _, t := range toks {
		if strings.Contains(desc, " "+t+" ") {
			score += 10
		} else if strings.Contains(desc, t) {
			score += 3
		} else if requireAll {
			return 0
		}
	}
	if score == 0 {
		return 0
	}
	dl := strings.ToLower(d.Desc + " " + d.Name)
	if strings.Contains(dl, "recommended") {
		score += 4
	}
	if strings.Contains(dl, "-en.ppd") || strings.Contains(dl, "escpr") {
		score += 2
	}
	if strings.Contains(dl, "foomatic") {
		score -= 1
	}
	return score
}

func searchDrivers(q string, requireAll bool, limit int) []Driver {
	toks := tokens(q)
	if len(toks) == 0 {
		return []Driver{}
	}
	type sc struct {
		d Driver
		s int
	}
	var res []sc
	for _, d := range drivers() {
		if s := scoreDriver(d, toks, requireAll); s > 0 {
			res = append(res, sc{d, s})
		}
	}
	sort.SliceStable(res, func(a, b int) bool { return res[a].s > res[b].s })
	out := []Driver{}
	for i := 0; i < len(res) && i < limit; i++ {
		out = append(out, res[i].d)
	}
	return out
}

var reModelTok = regexp.MustCompile(`^([a-z]+)(\d{2,})$`)

// Kalau driver persis tidak ada, cari model saudara: merek sama, seri huruf sama,
// jumlah digit sama, nomor terdekat (mis. L3210 → L3250, L3150, L3110).
func similarDrivers(q string, limit int) []Driver {
	toks := tokens(q)
	if len(toks) < 2 {
		return nil
	}
	brand := toks[0]
	var prefix string
	var num, digits int
	for _, t := range toks[1:] {
		if m := reModelTok.FindStringSubmatch(t); m != nil {
			prefix, digits = m[1], len(m[2])
			num, _ = strconv.Atoi(m[2])
			break
		}
	}
	if prefix == "" {
		return nil
	}
	type sc struct {
		d    Driver
		dist int
	}
	var res []sc
	for _, d := range drivers() {
		dt := tokens(d.Desc)
		if len(dt) == 0 || dt[0] != brand {
			continue
		}
		for _, t := range dt[1:] {
			m := reModelTok.FindStringSubmatch(t)
			if m == nil || m[1] != prefix || len(m[2]) != digits {
				continue
			}
			n, _ := strconv.Atoi(m[2])
			dist := n - num
			if dist < 0 {
				dist = -dist
			}
			// utamakan driver resmi pabrikan (escpr dll) daripada foomatic generik
			if strings.Contains(strings.ToLower(d.Name), "foomatic") {
				dist += 100000
			}
			res = append(res, sc{d, dist})
			break
		}
	}
	sort.SliceStable(res, func(a, b int) bool { return res[a].dist < res[b].dist })
	var out []Driver
	for i := 0; i < len(res) && len(out) < limit; i++ {
		d := res[i].d
		d.Desc += "  (model mirip)"
		out = append(out, d)
	}
	return out
}

// Saran driver untuk satu perangkat: cocokkan merek+model, butuh minimal merek & model.
func suggestFor(dev Device) []Driver {
	var sug []Driver
	model := dev.Model
	if model == "" || model == "Unknown" {
		model = dev.Info
	}
	toks := tokens(model)
	if len(toks) >= 2 {
		sug = searchDrivers(strings.Join(toks, " "), true, 6)
		if len(sug) == 0 {
			sug = similarDrivers(strings.Join(toks, " "), 6)
		}
	}
	// printer jaringan modern bisa driverless (IPP Everywhere)
	if strings.HasPrefix(dev.URI, "ipp") || strings.HasPrefix(dev.URI, "dnssd") {
		sug = append([]Driver{{"everywhere", "IPP Everywhere (driverless, disarankan untuk printer jaringan)"}}, sug...)
	}
	if sug == nil {
		sug = []Driver{}
	}
	return sug
}

// ---------- perangkat ----------

var (
	devMu    sync.Mutex
	devKnown = map[string]bool{}
)

func scanDevices() []Device {
	out, _ := exec.Command("lpinfo", "-l", "-v", "--timeout", "8").Output()
	var list []Device
	var cur *Device
	flush := func() {
		// lewati entri backend kosong (uri tanpa ":", mis. "ipp", "socket")
		if cur != nil && strings.Contains(cur.URI, ":") {
			list = append(list, *cur)
		}
	}
	for _, line := range strings.Split(string(out), "\n") {
		if uri, ok := strings.CutPrefix(line, "Device: uri = "); ok {
			flush()
			cur = &Device{URI: strings.TrimSpace(uri)}
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok {
			continue
		}
		switch k {
		case "class":
			cur.Class = v
		case "info":
			cur.Info = v
		case "make-and-model":
			cur.Model = v
		case "device-id":
			cur.DeviceID = v
		case "location":
			cur.Location = v
		}
	}
	flush()

	inst := map[string][]string{}
	for _, q := range queues() {
		inst[q.Device] = append(inst[q.Device], q.Name)
	}
	devMu.Lock()
	for i := range list {
		list[i].Installed = inst[list[i].URI]
		if list[i].Installed == nil {
			list[i].Installed = []string{}
		}
		list[i].Suggest = suggestFor(list[i])
		devKnown[list[i].URI] = true
	}
	devMu.Unlock()
	// serial port bawaan biasanya bukan printer → taruh paling bawah
	sort.SliceStable(list, func(a, b int) bool {
		return list[a].Class != "serial" && list[b].Class == "serial"
	})
	if list == nil {
		list = []Device{}
	}
	return list
}

// ---------- test page ----------

var testPageCandidates = []string{
	"/usr/share/cups/data/testprint",
	"/usr/local/share/cups/data/testprint",
}

func testPageFile() string {
	for _, p := range testPageCandidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

var reRequestID = regexp.MustCompile(`request id is (\S+)`)

// "request id is gemari-print-9 (1 file(s))" → "gemari-print-9"
func parseRequestID(out string) string {
	if m := reRequestID.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

// ---------- validasi ----------

var (
	reName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-]{0,126}$`)
	reNetURI = regexp.MustCompile(`^(ipp|ipps|socket|lpd|http|https)://[A-Za-z0-9.\-\[\]:]+(:[0-9]+)?(/[^\s]*)?$`)
)

func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if len(s) > 127 {
		s = s[:127]
	}
	return s
}

func validURI(uri string) bool {
	devMu.Lock()
	known := devKnown[uri]
	devMu.Unlock()
	return known || reNetURI.MatchString(uri)
}

func validDriver(name string) bool {
	if name == "everywhere" {
		return true
	}
	drivers()
	driverMu.Lock()
	defer driverMu.Unlock()
	return driverSet[name]
}

func queueExists(name string) bool {
	for _, q := range queues() {
		if q.Name == name {
			return true
		}
	}
	return false
}

func boolOpt(b bool) string {
	if b {
		return "printer-is-shared=true"
	}
	return "printer-is-shared=false"
}

// ---------- HTTP ----------

func isLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func admin(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopback(r) {
			writeJSON(w, 403, map[string]string{"error": "Pengaturan printer hanya bisa dari PC server."})
			return
		}
		if r.Header.Get("X-PM-Token") != adminToken {
			writeJSON(w, 403, map[string]string{"error": "Token tidak valid, muat ulang halaman."})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]string{"error": "method"})
			return
		}
		h(w, r)
	}
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
	return json.NewDecoder(r.Body).Decode(v)
}

func fail(w http.ResponseWriter, msg string) {
	writeJSON(w, 400, map[string]string{"error": msg})
}

func registerAdmin(mux *http.ServeMux) {
	f, err := os.CreateTemp("", "print-monitor-printers-*.test")
	if err == nil {
		f.WriteString(getPrintersTest)
		f.Close()
		printersTestFile = f.Name()
	}
	// muat daftar driver di belakang supaya saran driver cepat saat scan
	go drivers()

	mux.HandleFunc("/api/admin/status", admin(func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		writeJSON(w, 200, map[string]any{
			"sharing":   sharingEnabled(),
			"queues":    queues(),
			"hostname":  host,
			"addresses": addresses(),
		})
	}))

	mux.HandleFunc("/api/admin/devices", admin(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		devs := scanDevices()
		writeJSON(w, 200, map[string]any{"devices": devs, "ms": time.Since(start).Milliseconds()})
	}))

	mux.HandleFunc("/api/admin/drivers", admin(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		res := searchDrivers(q, true, 40)
		if len(res) == 0 {
			res = append([]Driver{}, similarDrivers(q, 15)...)
		}
		writeJSON(w, 200, map[string]any{"drivers": res})
	}))

	mux.HandleFunc("/api/admin/sharing", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Enabled bool }
		if decode(r, &req) != nil {
			fail(w, "request tidak valid")
			return
		}
		flag := "--no-share-printers"
		if req.Enabled {
			flag = "--share-printers"
		}
		if out, err := runErr("cupsctl", flag); err != nil {
			fail(w, "Gagal mengubah sharing: "+out)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "sharing": sharingEnabled()})
	}))

	mux.HandleFunc("/api/admin/share", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name   string
			Shared bool
		}
		if decode(r, &req) != nil || !reName.MatchString(req.Name) || !queueExists(req.Name) {
			fail(w, "Printer tidak ditemukan")
			return
		}
		if out, err := runErr("lpadmin", "-p", req.Name, "-o", boolOpt(req.Shared)); err != nil {
			fail(w, "Gagal: "+out)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/admin/default", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name string }
		if decode(r, &req) != nil || !reName.MatchString(req.Name) || !queueExists(req.Name) {
			fail(w, "Printer tidak ditemukan")
			return
		}
		if out, err := runErr("lpadmin", "-d", req.Name); err != nil {
			fail(w, "Gagal: "+out)
			return
		}
		// default milik user juga, karena itu yang dipakai aplikasi di PC ini
		runErr("lpoptions", "-d", req.Name)
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	// Batalkan satu job. Hanya job yang masih di antrian (belum selesai) yang boleh.
	mux.HandleFunc("/api/admin/cancel", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Printer string
			ID      int
		}
		if decode(r, &req) != nil || !reName.MatchString(req.Printer) || req.ID <= 0 {
			fail(w, "request tidak valid")
			return
		}
		found := false
		for _, j := range parseJobs(run("lpstat", "-W", "not-completed", "-o", req.Printer), "antri") {
			if j.ID == req.ID && j.Printer == req.Printer {
				found = true
				break
			}
		}
		if !found {
			fail(w, "Job sudah selesai atau tidak ada di antrian.")
			return
		}
		if out, err := runErr("cancel", req.Printer+"-"+strconv.Itoa(req.ID)); err != nil {
			fail(w, "Gagal membatalkan: "+out)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	// Cetak halaman uji standar CUPS (berisi nama printer, driver, ukuran kertas,
	// dan pola warna) ke satu printer.
	mux.HandleFunc("/api/admin/testpage", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name string }
		if decode(r, &req) != nil || !reName.MatchString(req.Name) || !queueExists(req.Name) {
			fail(w, "Printer tidak ditemukan")
			return
		}
		file := testPageFile()
		if file == "" {
			fail(w, "File test page CUPS tidak ditemukan di sistem ini.")
			return
		}
		out, err := runErr("lp", "-d", req.Name, "-t", "Test page - Print Monitor", file)
		if err != nil {
			fail(w, "Gagal mengirim test page: "+out)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "job": parseRequestID(out)})
	}))

	// Batalkan semua job yang masih antri di satu printer.
	mux.HandleFunc("/api/admin/cancel-all", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Printer string }
		if decode(r, &req) != nil || !reName.MatchString(req.Printer) || !queueExists(req.Printer) {
			fail(w, "Printer tidak ditemukan")
			return
		}
		if out, err := runErr("cancel", "-a", req.Printer); err != nil {
			fail(w, "Gagal membatalkan: "+out)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/admin/add", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name, Info, Location, URI, Driver string
			Shared, Default                   bool
		}
		if decode(r, &req) != nil {
			fail(w, "request tidak valid")
			return
		}
		req.Info, req.Location = cleanText(req.Info), cleanText(req.Location)
		switch {
		case !reName.MatchString(req.Name):
			fail(w, "Nama printer hanya boleh huruf, angka, titik, strip, garis bawah (tanpa spasi).")
			return
		case queueExists(req.Name):
			fail(w, "Nama printer \""+req.Name+"\" sudah dipakai.")
			return
		case !validURI(req.URI):
			fail(w, "Alamat perangkat tidak dikenal. Scan ulang perangkat dulu.")
			return
		case !validDriver(req.Driver):
			fail(w, "Driver tidak ditemukan.")
			return
		case req.Driver == "everywhere" && !(strings.HasPrefix(req.URI, "ipp") || strings.HasPrefix(req.URI, "dnssd") || strings.HasPrefix(req.URI, "http")):
			fail(w, "IPP Everywhere hanya untuk printer jaringan (ipp/dnssd). Pilih driver PPD untuk perangkat ini.")
			return
		}
		args := []string{"-p", req.Name, "-v", req.URI, "-m", req.Driver, "-o", boolOpt(req.Shared)}
		if req.Info != "" {
			args = append(args, "-D", req.Info)
		}
		if req.Location != "" {
			args = append(args, "-L", req.Location)
		}
		args = append(args, "-E")
		if out, err := runErr("lpadmin", args...); err != nil {
			fail(w, "Gagal menambah printer: "+out)
			return
		}
		if req.Default {
			runErr("lpadmin", "-d", req.Name)
			runErr("lpoptions", "-d", req.Name)
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}
