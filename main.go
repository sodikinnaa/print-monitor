// Print Monitor - aplikasi desktop untuk melihat antrian & riwayat printer CUPS.
//
// Binary tunggal: UI di-embed, data diambil dari lpstat/ipptool, jendela dibuka
// lewat Chrome/Chromium/Brave mode --app. Menutup jendela = aplikasi berhenti.
//
//	print-monitor                  buka jendela aplikasi
//	print-monitor --server --lan   mode server saja, bisa dibuka dari jaringan
//
// Semua printer CUPS terbaca otomatis; pilih printer dari dropdown di UI.
package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed web/index.html
var indexHTML []byte

//go:embed assets/logo.svg
var logoSVG []byte

//go:embed assets/icons/256.png
var logoPNG []byte

const getJobsTest = `{
  OPERATION Get-Jobs
  GROUP operation-attributes-tag
  ATTR charset attributes-charset utf-8
  ATTR naturalLanguage attributes-natural-language en
  ATTR uri printer-uri $uri
  ATTR keyword which-jobs all
  ATTR keyword requested-attributes job-id,job-state,time-at-creation,time-at-processing,time-at-completed
}
`

var testFile string

// diisi saat build lewat -ldflags "-X main.version=..."
var version = "dev"

type Job struct {
	ID        int     `json:"id"`
	Printer   string  `json:"printer"`
	User      string  `json:"user"`
	Size      int64   `json:"size"`
	Time      *string `json:"time"`
	Created   *string `json:"created"`
	Completed *string `json:"completed"`
	Status    string  `json:"status"`
}

type Printer struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Detail   string `json:"detail"`
	Device   string `json:"device"`
	Default  bool   `json:"default"`
	Printing int    `json:"printing"`
}

type Snapshot struct {
	Printers []*Printer `json:"printers"`
	Jobs     []*Job     `json:"jobs"`
	Updated  string     `json:"updated"`
	Notice   string     `json:"notice,omitempty"`
}

func run(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	hideConsole(cmd)
	out, _ := cmd.Output()
	return string(out)
}

func isoPtr(t time.Time) *string {
	s := t.Format("2006-01-02T15:04:05")
	return &s
}

// Format baris lpstat: <printer-id> <user...> <size> <Day DD Mon YYYY HH:MM:SS AM TZ>
func parseJobs(text, status string) []*Job {
	var jobs []*Job
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		t := strings.Fields(sc.Text())
		if len(t) < 10 {
			continue
		}
		j := &Job{Status: status}
		if i := strings.LastIndex(t[0], "-"); i > 0 {
			j.Printer = t[0][:i]
			j.ID, _ = strconv.Atoi(t[0][i+1:])
		}
		n := len(t)
		j.User = strings.Join(t[1:n-8], " ")
		j.Size, _ = strconv.ParseInt(t[n-8], 10, 64)
		if ts, err := time.ParseInLocation("Mon 02 Jan 2006 03:04:05 PM", strings.Join(t[n-7:n-1], " "), time.Local); err == nil {
			j.Time = isoPtr(ts)
		}
		jobs = append(jobs, j)
	}
	return jobs
}

var ippLine = regexp.MustCompile(`^(job-id|time-at-creation|time-at-processing|time-at-completed) \(integer\) = (\d+)`)

// job-state IPP (RFC 8011): disimpan sebagai angka di map waktu dengan kunci "job-state"
var ippJobStates = map[string]int64{"pending": 3, "pending-held": 4, "processing": 5,
	"processing-stopped": 6, "canceled": 7, "aborted": 8, "completed": 9}

func ippTimes() map[int]map[string]int64 {
	// URI server (bukan per printer) → job dari semua printer sekaligus
	out := run("ipptool", "-t", "-v", "ipp://localhost/", testFile)
	times := map[int]map[string]int64{}
	cur := map[string]int64{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "-- separator --" {
			cur = map[string]int64{}
			continue
		}
		if st, ok := strings.CutPrefix(line, "job-state (enum) = "); ok {
			cur["job-state"] = ippJobStates[st]
			continue
		}
		if m := ippLine.FindStringSubmatch(line); m != nil {
			v, _ := strconv.ParseInt(m[2], 10, 64)
			cur[m[1]] = v
			if id, ok := cur["job-id"]; ok {
				times[int(id)] = cur
			}
		}
	}
	return times
}

// Daftar printer dari CUPS, dibaca ulang tiap refresh supaya printer baru langsung muncul.
func printers() []*Printer {
	var list []*Printer
	byName := map[string]*Printer{}
	var cur *Printer
	for _, line := range strings.Split(run("lpstat", "-p"), "\n") {
		if strings.HasPrefix(line, "printer ") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			cur = &Printer{Name: f[1], Detail: line, Printing: -1}
			switch {
			case strings.Contains(line, "disabled"):
				cur.State = "nonaktif"
			case strings.Contains(line, "now printing "):
				cur.State = "mencetak"
				_, after, _ := strings.Cut(line, "now printing ")
				id := strings.TrimSuffix(strings.Fields(after)[0], ".")
				if i := strings.LastIndex(id, "-"); i >= 0 {
					cur.Printing, _ = strconv.Atoi(id[i+1:])
				}
			default:
				cur.State = "siap"
			}
			list = append(list, cur)
			byName[cur.Name] = cur
		} else if cur != nil && strings.TrimSpace(line) != "" {
			cur.Detail += "\n" + line
		}
	}
	if _, def, ok := strings.Cut(run("lpstat", "-d"), "destination: "); ok {
		if p := byName[strings.TrimSpace(def)]; p != nil {
			p.Default = true
		}
	}
	for _, line := range strings.Split(run("lpstat", "-v"), "\n") {
		if rest, ok := strings.CutPrefix(line, "device for "); ok {
			if name, dev, ok := strings.Cut(rest, ": "); ok && byName[name] != nil {
				byName[name].Device = dev
			}
		}
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].Default && !list[b].Default })
	if list == nil {
		list = []*Printer{}
	}
	return list
}

func snapshot() Snapshot {
	if runtime.GOOS == "windows" {
		return winSnapshotFrom(winQuery())
	}
	// tanpa nama printer → job dari semua printer
	active := parseJobs(run("lpstat", "-W", "not-completed", "-o"), "antri")
	done := parseJobs(run("lpstat", "-W", "completed", "-o"), "selesai")
	prs := printers()

	printing := map[string]int{}
	for _, p := range prs {
		printing[p.Name] = p.Printing
	}
	for _, j := range active {
		if id, ok := printing[j.Printer]; ok && id == j.ID {
			j.Status = "mencetak"
		}
	}

	times := ippTimes()
	jobs := append(active, done...)
	for _, j := range jobs {
		t := times[j.ID]
		if v := t["time-at-creation"]; v > 0 {
			j.Created = isoPtr(time.Unix(v, 0))
		} else {
			j.Created = j.Time
		}
		if j.Status == "selesai" {
			switch t["job-state"] {
			case 7:
				j.Status = "dibatalkan"
			case 8:
				j.Status = "gagal"
			}
			if v := t["time-at-completed"]; v > 0 {
				j.Completed = isoPtr(time.Unix(v, 0))
			}
		} else if t["job-state"] == 4 {
			j.Status = "ditahan"
		}
		j.Time = j.Created
	}
	sort.Slice(jobs, func(a, b int) bool { return jobs[a].ID > jobs[b].ID })
	if jobs == nil {
		jobs = []*Job{}
	}
	return Snapshot{Printers: prs, Jobs: jobs, Updated: time.Now().Format("2006-01-02T15:04:05")}
}

func findBrowser() string {
	for _, p := range platformBrowsers() {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	for _, b := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "microsoft-edge"} {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

func main() {
	showVersion := flag.Bool("version", false, "tampilkan versi")
	serverOnly := flag.Bool("server", false, "jalankan server saja tanpa membuka jendela")
	lan := flag.Bool("lan", false, "buka akses dari perangkat lain di jaringan (dengan --server)")
	port := flag.Int("port", 0, "port (default: acak untuk mode jendela, 8631 untuk --server)")
	flag.Parse()
	if *showVersion {
		fmt.Println("print-monitor", version)
		return
	}

	tmp, err := os.CreateTemp("", "print-monitor-*.test")
	if err != nil {
		log.Fatal(err)
	}
	tmp.WriteString(getJobsTest)
	tmp.Close()
	testFile = tmp.Name()
	defer os.Remove(testFile)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/jobs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(snapshot())
	})
	// fitur admin (setup/share/batalkan job) memakai alat CUPS, jadi hanya di Linux;
	// tanpa token di halaman, UI otomatis menyembunyikannya
	adminOn := runtime.GOOS != "windows"
	if adminOn {
		registerAdmin(mux)
		defer os.Remove(printersTestFile)
	}
	mux.HandleFunc("/logo.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write(logoSVG)
	})
	mux.HandleFunc("/logo.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(logoPNG)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		page := indexHTML
		if adminOn && isLoopback(r) {
			// token admin hanya diberikan ke halaman yang dibuka dari PC ini
			page = []byte(strings.Replace(string(indexHTML), "__PM_TOKEN__", adminToken, 1))
		}
		w.Write(page)
	})

	host := "127.0.0.1"
	if *serverOnly && *lan {
		host = "0.0.0.0"
	}
	p := *port
	if p == 0 && *serverOnly {
		p = 8631
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, p))
	if err != nil {
		log.Fatal(err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)

	if *serverOnly {
		fmt.Println("Print Monitor server:", url)
		log.Fatal(http.Serve(ln, mux))
	}

	go http.Serve(ln, mux)

	browser := findBrowser()
	if browser == "" {
		fmt.Println("Chrome/Chromium tidak ditemukan, membuka di browser default:", url)
		openDefault(url)
		select {}
	}
	cfg, _ := os.UserConfigDir()
	profile := filepath.Join(cfg, "print-monitor", "browser")
	cmd := exec.Command(browser,
		"--app="+url,
		"--user-data-dir="+profile,
		"--window-size=1100,800",
		"--no-first-run",
		"--no-default-browser-check",
		"--class=PrintMonitor",
	)
	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}
