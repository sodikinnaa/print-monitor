package main

// Sumber data untuk Windows: Print Spooler lewat PowerShell (tanpa hak admin).
//   - printer: Win32_Printer
//   - antrian: Win32_PrintJob
//   - riwayat: event 307 di log Microsoft-Windows-PrintService/Operational
//     (log ini mati secara default; aktifkan sekali sebagai admin, lihat README)
//
// File ini tanpa build tag supaya parsernya bisa dites di Linux.

import (
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const winScript = `
$ErrorActionPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$p = @(Get-CimInstance Win32_Printer | ForEach-Object { [pscustomobject]@{
  Name = $_.Name; Default = [bool]$_.Default; Status = [int]$_.PrinterStatus
  Offline = [bool]$_.WorkOffline; Port = $_.PortName; Driver = $_.DriverName; Shared = [bool]$_.Shared } })
$j = @(Get-CimInstance Win32_PrintJob | ForEach-Object { [pscustomobject]@{
  Name = $_.Name; Id = [int]$_.JobId; Owner = $_.Owner; Host = $_.HostPrintQueue
  Size = [int64]$_.Size; Mask = [int]$_.StatusMask
  Time = $(if ($_.TimeSubmitted) { $_.TimeSubmitted.ToString('s') } else { '' }) } })
$h = @(Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-PrintService/Operational'; Id = 307 } -MaxEvents 1000 |
  ForEach-Object { [pscustomobject]@{
    Id = [int]$_.Properties[0].Value; User = [string]$_.Properties[2].Value; Host = [string]$_.Properties[3].Value
    Printer = [string]$_.Properties[4].Value; Size = [int64]$_.Properties[6].Value; Time = $_.TimeCreated.ToString('s') } })
$log = Get-WinEvent -ListLog 'Microsoft-Windows-PrintService/Operational'
[pscustomobject]@{ printers = $p; jobs = $j; history = $h; historyOn = [bool]$log.IsEnabled } | ConvertTo-Json -Depth 3 -Compress
`

type winPrinter struct {
	Name    string
	Default bool
	Status  int // PrinterStatus: 3 idle, 4 printing, 7 offline
	Offline bool
	Port    string
	Driver  string
	Shared  bool
}

type winJob struct {
	Name  string // "<printer>, <id>"
	ID    int    `json:"Id"`
	Owner string
	Host  string
	Size  int64
	Mask  int
	Time  string
}

type winEvent struct {
	ID      int `json:"Id"`
	User    string
	Host    string
	Printer string
	Size    int64
	Time    string
}

type winData struct {
	Printers  []winPrinter `json:"printers"`
	Jobs      []winJob     `json:"jobs"`
	History   []winEvent   `json:"history"`
	HistoryOn bool         `json:"historyOn"`
}

// StatusMask Win32_PrintJob
const (
	jobPaused   = 0x1
	jobError    = 0x2
	jobDeleting = 0x4
	jobPrinting = 0x10
	jobOffline  = 0x20
	jobPaperOut = 0x40
	jobBlocked  = 0x200
	jobUserInt  = 0x400
)

func encodePS(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2], b[i*2+1] = byte(c), byte(c>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func winQuery() winData {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodePS(winScript))
	hideConsole(cmd)
	out, _ := cmd.Output()
	var d winData
	json.Unmarshal(out, &d)
	return d
}

// "PC01" / "\\PC01" → "PC01"
func cleanHost(h string) string { return strings.TrimLeft(strings.TrimSpace(h), `\`) }

func sender(user, host string) string {
	user, host = strings.TrimSpace(user), cleanHost(host)
	switch {
	case user == "":
		return host
	case host == "":
		return user
	}
	return user + "@" + host
}

func isoOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func winSnapshotFrom(d winData) Snapshot {
	prs := []*Printer{}
	for _, wp := range d.Printers {
		p := &Printer{Name: wp.Name, Device: wp.Port, Default: wp.Default, Printing: -1, State: "siap"}
		if wp.Offline || wp.Status == 7 {
			p.State = "nonaktif"
		} else if wp.Status == 4 {
			p.State = "mencetak"
		}
		p.Detail = "printer " + wp.Name + " (" + wp.Driver + ")"
		if wp.Offline {
			p.Detail += "\n\tPrinter dalam mode offline."
		}
		if wp.Shared {
			p.Detail += "\n\tDi-share ke jaringan."
		}
		prs = append(prs, p)
	}
	byName := map[string]*Printer{}
	for _, p := range prs {
		byName[p.Name] = p
	}

	jobs := []*Job{}
	seen := map[string]bool{}
	for _, wj := range d.Jobs {
		printer := wj.Name
		if i := strings.LastIndex(printer, ","); i > 0 {
			printer = printer[:i]
		}
		j := &Job{ID: wj.ID, Printer: printer, User: sender(wj.Owner, wj.Host), Size: wj.Size, Status: "antri"}
		switch {
		case wj.Mask&jobPrinting != 0:
			j.Status = "mencetak"
			if p := byName[printer]; p != nil {
				p.State, p.Printing = "mencetak", wj.ID
			}
		case wj.Mask&(jobError|jobOffline|jobPaperOut|jobBlocked|jobUserInt) != 0:
			j.Status = "ditahan"
		case wj.Mask&jobPaused != 0:
			j.Status = "ditahan"
		case wj.Mask&jobDeleting != 0:
			j.Status = "dibatalkan"
		}
		j.Created = isoOrNil(wj.Time)
		j.Time = j.Created
		seen[printer+"\x00"+strconv.Itoa(wj.ID)] = true
		jobs = append(jobs, j)
	}
	for _, e := range d.History {
		if seen[e.Printer+"\x00"+strconv.Itoa(e.ID)] {
			continue
		}
		t := isoOrNil(e.Time)
		jobs = append(jobs, &Job{ID: e.ID, Printer: e.Printer, User: sender(e.User, e.Host), Size: e.Size,
			Status: "selesai", Time: t, Created: t, Completed: t})
	}
	// urutkan dari yang terbaru; ID spooler Windows bisa berulang setelah restart, jadi pakai waktu
	sort.SliceStable(jobs, func(a, b int) bool {
		ta, tb := "", ""
		if jobs[a].Time != nil {
			ta = *jobs[a].Time
		}
		if jobs[b].Time != nil {
			tb = *jobs[b].Time
		}
		if ta != tb {
			return ta > tb
		}
		return jobs[a].ID > jobs[b].ID
	})
	sort.SliceStable(prs, func(a, b int) bool { return prs[a].Default && !prs[b].Default })
	snap := Snapshot{Printers: prs, Jobs: jobs, Updated: time.Now().Format("2006-01-02T15:04:05")}
	if !d.HistoryOn {
		snap.Notice = "Riwayat cetak Windows belum aktif, jadi yang tampil hanya antrian. " +
			"Aktifkan sekali lewat Command Prompt (Run as administrator): " +
			"wevtutil sl Microsoft-Windows-PrintService/Operational /e:true"
	}
	return snap
}
