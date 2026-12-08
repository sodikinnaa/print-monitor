package main

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"unicode/utf16"
)

// contoh keluaran ConvertTo-Json dari winScript
const winSample = `{"printers":[
 {"Name":"Microsoft Print to PDF","Default":false,"Status":3,"Offline":false,"Port":"PORTPROMPT:","Driver":"Microsoft Print To PDF","Shared":false},
 {"Name":"EPSON L3210 Series","Default":true,"Status":3,"Offline":false,"Port":"USB001","Driver":"EPSON L3210 Series","Shared":true},
 {"Name":"Kantor Lama","Default":false,"Status":7,"Offline":true,"Port":"IP_10.0.0.9","Driver":"HP","Shared":false}],
"jobs":[
 {"Name":"EPSON L3210 Series, 12","Id":12,"Owner":"budi","Host":"\\\\LAPTOP-BUDI","Size":20480,"Mask":16,"Time":"2026-12-08T09:01:00"},
 {"Name":"EPSON L3210 Series, 13","Id":13,"Owner":"sari","Host":"\\\\PC-SARI","Size":1024,"Mask":0,"Time":"2026-12-08T09:02:00"},
 {"Name":"Kantor Lama, 3","Id":3,"Owner":"sari","Host":"","Size":10,"Mask":32,"Time":"2026-12-08T08:00:00"}],
"history":[
 {"Id":12,"User":"budi","Host":"\\\\LAPTOP-BUDI","Printer":"EPSON L3210 Series","Size":20480,"Time":"2026-12-08T09:01:30"},
 {"Id":11,"User":"budi","Host":"\\\\LAPTOP-BUDI","Printer":"EPSON L3210 Series","Size":5000,"Time":"2026-12-08T08:30:00"}],
"historyOn":true}`

func TestWinSnapshot(t *testing.T) {
	var d winData
	if err := json.Unmarshal([]byte(winSample), &d); err != nil {
		t.Fatal(err)
	}
	s := winSnapshotFrom(d)

	if len(s.Printers) != 3 || s.Printers[0].Name != "EPSON L3210 Series" || !s.Printers[0].Default {
		t.Fatalf("printer default harus paling atas: %+v", s.Printers)
	}
	epson := s.Printers[0]
	if epson.State != "mencetak" || epson.Printing != 12 || epson.Device != "USB001" {
		t.Errorf("epson: %+v", epson)
	}
	for _, p := range s.Printers {
		if p.Name == "Kantor Lama" && p.State != "nonaktif" {
			t.Errorf("printer offline harus nonaktif: %+v", p)
		}
	}

	// job 12 ada di antrian dan riwayat → hanya sekali
	if len(s.Jobs) != 4 {
		t.Fatalf("jumlah job = %d, mau 4", len(s.Jobs))
	}
	want := []struct {
		id             int
		user, status   string
		completedIsSet bool
	}{
		{13, "sari@PC-SARI", "antri", false},
		{12, "budi@LAPTOP-BUDI", "mencetak", false},
		{11, "budi@LAPTOP-BUDI", "selesai", true},
		{3, "sari", "ditahan", false},
	}
	for i, w := range want {
		j := s.Jobs[i]
		if j.ID != w.id || j.User != w.user || j.Status != w.status || (j.Completed != nil) != w.completedIsSet {
			t.Errorf("job[%d] = %+v, mau %+v", i, j, w)
		}
	}
	if s.Notice != "" {
		t.Errorf("notice harus kosong saat riwayat aktif: %q", s.Notice)
	}
}

func TestWinSnapshotEmpty(t *testing.T) {
	s := winSnapshotFrom(winData{})
	if s.Printers == nil || s.Jobs == nil {
		t.Fatal("printers/jobs harus [] bukan null di JSON")
	}
	if s.Notice == "" {
		t.Error("harus ada notice kalau riwayat Windows belum aktif")
	}
}

func TestEncodePS(t *testing.T) {
	b, err := base64.StdEncoding.DecodeString(encodePS("Get-Printer é"))
	if err != nil || len(b)%2 != 0 {
		t.Fatal(err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	if got := string(utf16.Decode(u)); got != "Get-Printer é" {
		t.Errorf("decode = %q", got)
	}
}
