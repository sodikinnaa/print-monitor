<p align="center"><img src="assets/icons/128.png" width="96" alt="Print Monitor logo"></p>

<h1 align="center">Print Monitor</h1>

<p align="center">
Aplikasi desktop Linux &amp; Windows untuk melihat antrian &amp; riwayat printer (CUPS / Windows Print Spooler), serta setup dan sharing printer lokal tanpa terminal.
<br>
<a href="https://github.com/sodikinnaa/print-monitor/releases/latest"><b>⬇ Download</b></a> ·
<a href="#instalasi">Instalasi</a> ·
<a href="#build-dari-source">Build</a>
</p>

---

## Fitur

**Monitor**
- Status printer (siap / mencetak / nonaktif), auto-refresh tiap 5 detik
- Antrian sekarang, riwayat semua job, dan rekap per pengirim (laptop / user)
- Deteksi job yang **kemungkinan dobel** (pengirim & ukuran sama dalam 10 menit)
- **Batalkan job** satu per satu atau semua antrian sekaligus (dengan konfirmasi; hanya dari PC server)
- Status job lengkap: antri, mencetak, ditahan, selesai, dibatalkan, gagal
- Dukungan banyak printer: pilih printer atau lihat semua sekaligus

- Tema **terang / gelap / ikuti sistem** (tersimpan otomatis)
- Banner peringatan saat printer mati / kabel terlepas, lengkap dengan alasannya

**Printer & Sharing**
- Aktifkan / matikan sharing printer CUPS ke jaringan
- Share / unshare per printer, jadikan printer default
- Scan printer USB & jaringan, lalu **setup** dengan saran driver otomatis
  (termasuk pencocokan "model mirip" kalau driver persis tidak tersedia, dan IPP Everywhere untuk printer jaringan)
- Alamat siap salin untuk menambahkan printer di laptop Windows / macOS lain

Pengaturan printer hanya bisa dilakukan dari PC itu sendiri dan dilindungi token acak per sesi. Mode server jaringan bersifat **read-only**.

## Instalasi

Unduh dari halaman [Releases](https://github.com/sodikinnaa/print-monitor/releases/latest).

### Debian / Ubuntu (.deb)

```sh
sudo apt install ./print-monitor_<versi>_amd64.deb
```

### Linux lain (tar.gz, tanpa sudo)

```sh
tar xzf print-monitor_<versi>_linux_amd64.tar.gz
cd print-monitor_<versi>_linux_amd64
./install.sh            # pasang ke ~/.local
./install.sh --uninstall
```

Setelah terpasang, buka **Print Monitor** dari menu aplikasi.

### Windows (.exe)

1. Unduh `print-monitor_<versi>_windows_amd64.exe` (atau `arm64` untuk PC ARM), lalu langsung buka.
   Versi `.zip` (berisi `print-monitor.exe`, README, LICENSE) juga tersedia.
2. Jendela aplikasi dibuka lewat Edge/Chrome yang sudah terpasang.

Versi Windows hanya untuk **monitor**: status printer, antrian, riwayat, dan rekap per pengirim.
Data diambil dari Print Spooler Windows. Fitur setup/sharing printer, batalkan job, dan perawatan masih khusus Linux (CUPS).

Riwayat cetak di Windows berasal dari log *PrintService Operational* yang mati secara default.
Aktifkan sekali lewat Command Prompt (*Run as administrator*):

```bat
wevtutil sl Microsoft-Windows-PrintService/Operational /e:true
```

Tanpa itu, yang tampil hanya antrian yang sedang berjalan.

> SmartScreen mungkin memperingatkan karena `.exe` belum ditandatangani: pilih **More info → Run anyway**.

### Kebutuhan

- CUPS client tools: `lpstat`, `lpinfo`, `lpadmin`, `ipptool`
  (`sudo apt install cups-client cups-ipp-utils`)
- Google Chrome / Chromium / Brave (dipakai sebagai jendela aplikasi; tanpa itu, browser default yang dibuka)
- Untuk setup & sharing printer: user harus anggota grup `lpadmin`

## Pemakaian

```sh
print-monitor                     # buka jendela aplikasi
print-monitor --server            # server saja di http://127.0.0.1:8631
print-monitor --server --lan      # bisa dibuka dari perangkat lain (read-only)
print-monitor --version
```

## Build dari source

Butuh Go 1.22+. Tidak ada dependensi eksternal / CGO.

```sh
go test ./...
go build -o print-monitor .
```

Paket rilis (`.deb` + `tar.gz`) dibuat dengan [GoReleaser](https://goreleaser.com):

```sh
goreleaser release --snapshot --clean   # hasil di dist/
```

## Rilis

CI berjalan di setiap push / PR (gofmt, vet, test, build paket snapshot).
Untuk membuat rilis baru:

```sh
git tag v0.2.0
git push origin v0.2.0
```

GitHub Actions akan membangun binary `amd64` & `arm64`, paket `.deb`, arsip `tar.gz`, dan checksum, lalu mempublikasikannya ke Releases.

## Lisensi

[MIT](LICENSE)
