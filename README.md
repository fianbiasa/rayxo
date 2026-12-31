<p align="center">
  <img src="public/images/rayxo-logo.png" alt="RAYXO" width="360">
</p>

<p align="center">
  <strong>Panel hosting gratis dan open source untuk VPS Ubuntu.</strong><br>
  Alternatif cPanel dan DirectAdmin: Admin, Reseller, dan User dalam satu panel, terpasang dengan satu perintah.
</p>

<p align="center">
  <a href="https://github.com/fianbiasa/rayxo/releases/latest"><img src="https://img.shields.io/github/v/release/fianbiasa/rayxo?label=rilis" alt="Rilis terbaru"></a>
  <img src="https://img.shields.io/badge/Ubuntu-24.04%20LTS-E95420?logo=ubuntu&logoColor=white" alt="Ubuntu 24.04 LTS">
  <a href="LICENSE"><img src="https://img.shields.io/badge/lisensi-AGPL--3.0-blue" alt="Lisensi AGPL-3.0"></a>
</p>

<p align="center">
  <a href="https://rayxopanel.com">Website</a> ·
  <a href="https://rayxopanel.com/docs/">Dokumentasi</a> ·
  <a href="https://rayxopanel.com/docs/installation/">Panduan instalasi</a> ·
  <a href="https://rayxopanel.com/changelog/">Changelog</a> ·
  <a href="https://github.com/fianbiasa/rayxo/discussions">Diskusi</a>
</p>

<p align="center">
  <img src=".github/screenshots/admin-dashboard.png" alt="Dashboard admin RAYXO" width="900">
</p>

> **Status:** rilis stabil, versi terbaru [v1.16.1](https://github.com/fianbiasa/rayxo/releases/latest). Lihat juga [Berikutnya](#berikutnya).

## Instalasi

Di server Ubuntu 24.04 yang masih bersih, sebagai root:

```bash
wget https://github.com/fianbiasa/rayxo/releases/latest/download/setup.sh
```

```bash
bash setup.sh --admin-email kamu@domainmu.com
```

Di akhir instalasi muncul alamat panel (`https://<hostname>:2222`), username, dan password admin. Password hanya ditampilkan sekali dan tidak masuk log.

Sebelum menjalankan, pastikan hostname server berupa FQDN dengan A record dan PTR yang mengarah ke IP server, dan port yang dibutuhkan sudah terbuka. `setup.sh` mengecek hostname, A record, dan PTR, lalu berhenti kalau ada yang belum siap; port tidak dicek. Detailnya ada di bawah atau di [panduan instalasi](https://rayxopanel.com/docs/installation/).

<details>
<summary><strong>Syarat lengkap dan port</strong></summary>

- Ubuntu 24.04 LTS yang masih bersih, akses root.
- Hostname berupa FQDN, misalnya `server1.domainmu.com`.
- **A record** hostname → IP publik server (kalau memakai Cloudflare: _DNS only_, bukan proxy). Tidak boleh ada AAAA record yang mengarah ke server lain.
- **PTR (reverse DNS)** IP publik → hostname, diatur lewat provider VPS.
- Port terbuka dari internet (firewall / security group provider VPS):

    | Port                             | Untuk                     |
    | -------------------------------- | ------------------------- |
    | 80, 443                          | Website dan Let's Encrypt |
    | 2222                             | Panel                     |
    | 22                               | SFTP dan SSH              |
    | 21, 35000–35999                  | FTP (passive)             |
    | 25, 110, 143, 465, 587, 993, 995 | Email (SMTP, POP3, IMAP)  |
    | 53 TCP dan UDP                   | DNS                       |

Dengan syarat itu terpenuhi, `setup.sh` otomatis memasang **SSL Let's Encrypt** untuk hostname (diperpanjang otomatis oleh `certbot.timer`), sehingga panel bisa dibuka normal di `https://<hostname>:2222`, dan `http://<hostname>` diarahkan ke sana.

</details>

<details>
<summary><strong>Pilihan instalasi, email panel, dan lupa password</strong></summary>

`setup.sh` dari sebuah rilis otomatis mengunduh paket rilis yang sama dari GitHub dan memverifikasi tanda tangan serta checksum-nya. Versi tertentu: `--version 1.16.1`. Versi PHP untuk website (default 7.4 sampai 8.5): `--php-versions "8.2 8.3 8.4"`; versi yang sudah terpasang tidak dihapus, dan sesudahnya versi PHP bisa ditambah, diperbarui, atau dihapus dari halaman Software di panel. `setup.sh` aman dijalankan ulang kalau berhenti di tengah. Pilihan lengkap: `bash setup.sh --help`.

**Server DNS terpisah (opsional).** Domain dari satu atau banyak server RAYXO bisa dijawab oleh server DNS sendiri (DNS cluster). Di server Ubuntu 24.04 lain yang masih bersih, pasang dengan `bash setup.sh --admin-email kamu@domainmu.com --mode dns-server`. Yang terpasang hanya PowerDNS dan panel sederhana; port yang dibutuhkan 53 (TCP dan UDP), 80, 443, 2222, dan 22, dan PTR tidak wajib. Hostname-nya menampilkan halaman info sederhana (nama bisnis hosting, alamat nameserver, dan apakah DNS-nya berjalan), sedangkan panelnya tetap di port 2222. Langkah menghubungkannya ada di [panduan DNS cluster](https://rayxopanel.com/docs/admin/dns-cluster/).

**Email panel** (verifikasi, reset password) dikirim lewat Postfix di server itu sendiri (port 587 dengan login `rayxo@<hostname>`) dan ditandatangani DKIM oleh OpenDKIM. Di akhir instalasi, `setup.sh` menampilkan rekaman DNS yang perlu dipasang beserta statusnya (✔/✘), dan menyimpannya di `/etc/rayxo/dns-records.txt`:

| Rekaman | Nama                              | Nilai                                               |
| ------- | --------------------------------- | --------------------------------------------------- |
| SPF     | TXT `<hostname>`                  | `v=spf1 a ~all`                                     |
| DKIM    | TXT `rayxo._domainkey.<hostname>` | `v=DKIM1; k=rsa; p=…` (kunci dibuat saat instalasi) |
| DMARC   | TXT `_dmarc.<hostname>`           | `v=DMARC1; p=none; adkim=r; aspf=r`                 |

Jalankan `setup.sh` lagi kapan saja untuk mengecek ulang statusnya.

**Lupa password admin?** Di server, sebagai root:

```bash
rayxo reset-password admin
```

Password baru ditampilkan sekali, dan semua session lama akun itu dikeluarkan.

</details>

## Kenapa RAYXO

- **Gratis, tanpa biaya lisensi.** Targetnya fitur minimal setara DirectAdmin, dengan kode yang bisa diperiksa siapa saja.
- **Panel web tidak pernah jadi root.** Panel jalan sebagai user biasa; semua perubahan sistem lewat agent `rayxod` dengan daftar aksi tertutup. Bug di panel tidak otomatis jadi akses root.
- **Setiap akun terisolasi.** Satu akun hosting adalah satu user Linux dengan home `0710` dan batas CPU, RAM, dan IO lewat cgroups. Satu situs dibobol tidak menular ke akun lain.
- **Familiar untuk pindahan.** Struktur folder dan port panel (2222) mengikuti DirectAdmin, halaman depan panel berisi ikon semua fitur per kelompok, dan `.htaccess` tetap jalan untuk WordPress.
- **Siap untuk jualan hosting.** Tiga level akses (Admin → Reseller → User), paket dengan overselling, serta branding dan nameserver sendiri per reseller.

## Yang sudah bisa dipakai

- **Web:** domain, subdomain, alias, pointer, redirect; Nginx → Apache → PHP-FPM per akun dengan PHP 7.4–8.5 per domain dan ionCube Loader opsional (arsipnya dicek SHA-256); pengaturan per website (halaman error, folder berpassword, proteksi hotlink, tipe MIME, CGI, `proc_open` di PHP bila paketnya mengizinkan, batas bandwidth dan disk); log dan laporan GoAccess, dengan alamat asli pengunjung juga untuk website di belakang proxy Cloudflare. Aturan Nginx per website lewat formulir: header respons, path seperti `/api` yang dijawab website atau aplikasi lain di akun yang sama, folder statis yang dikirim langsung dari disk, serta batas upload, waktu jawab, dan streaming untuk aplikasi Node.js dan Python. Aplikasi Node.js: jalankan sebuah domain sebagai app Node.js (Node 22) yang kamu build sendiri lewat SSH — panel menjalankannya dari folder website-nya sebagai service milik akun dalam sandbox (berhenti selama akun di-suspend, ikut backup, restore, dan pindah server) dan Nginx mengarahkan domain ke app itu. Aplikasi Python: jalankan sebuah domain sebagai app WSGI (misalnya Flask atau Django) atau ASGI (misalnya FastAPI) — panel menyiapkan virtualenv dan memasang `requirements.txt` sebagai user akun, menjalankan app dengan gunicorn sebagai service milik akun (juga berhenti selama akun di-suspend dan ikut backup, restore, dan pindah server), lalu baru mengarahkan domain ke app itu. Halaman aplikasi Node.js dan Python menampilkan keadaannya saat itu, beserta pesan error terakhirnya kalau terus berhenti.
- **SSL:** Let's Encrypt otomatis termasuk wildcard dan `mail.<domain>`, sertifikat sendiri, CSR, dan self-signed.
- **Database:** MariaDB dengan phpMyAdmin sekali klik, import/export, periksa dan perbaiki tabel, akses dari luar server per IP. PostgreSQL juga tersedia: database dan role per akun dengan detail koneksi siap pakai, plus import/export dump; databasenya ikut backup, restore, dan pindah server beserta role-nya. Redis bisa dinyalakan sendiri oleh akun dari menu Redis: satu instance khusus akun lewat socket pribadi, dipakai dari website, SSH, dan cron job, dengan ekstensi phpredis di semua versi PHP (berhenti selama akun di-suspend).
- **WordPress:** pasang WordPress sekali klik dari menu WordPress (database dan user-nya dibuat otomatis, bahasa Indonesia atau English), lalu kelola situsnya dari panel: update core, plugin, dan tema, ganti password admin, mode maintenance, dan hapus situs beserta database-nya bila mau. Situs WordPress yang sudah ada, misalnya pindahan dari cPanel atau DirectAdmin, bisa dicari dan dikelola juga. Coba perubahan dulu di salinan staging (subdomain sendiri, database sendiri, bisa dikunci password), lalu terbitkan ke situs live; situs live dicadangkan dulu ke `~/backups` dan bisa dipulihkan dari halaman Backup. Tiap situs bisa diperbarui otomatis tiap malam (rilis minor saja, atau core, plugin, dan tema), dengan notifikasi kalau gagal, dan admin melihat daftar semua situs WordPress beserta versinya. Semua dijalankan dengan WP-CLI sebagai user akun itu sendiri, di dalam batas resource-nya.
- **Aplikasi (Laravel):** pasang Laravel di folder sendiri dari sebuah domain lewat menu Aplikasi; RAYXO membuatnya dengan Composer sebagai user akun, dengan PHP 8.3 ke atas dan database SQLite atau MySQL sendiri, lalu domainnya menampilkan folder `public` aplikasi itu (`.htaccess` Laravel sendiri yang mengarahkan ke `index.php`).
- **Git deploy:** deploy website dari repositori Git ke folder sebuah domain lewat menu Git, kapan pun diminta atau otomatis setiap ada push lewat webhook (GitHub, GitLab, Gitea, Forgejo, Gogs, Bitbucket; tiap repositori punya alamat dan secret sendiri). Repositori publik lewat HTTPS, repositori privat lewat SSH dengan deploy key yang dibuat panel untuk repositori itu. Perintah setelah deploy (misalnya `composer install`) dijalankan sebagai user akun, aplikasi Node.js atau Python di domain itu ikut direstart, push yang datang saat deploy berjalan digabung jadi satu deploy berikutnya, dan riwayat deploy menyimpan log tiap deploy. Repositorinya ikut backup, restore, dan pindah server.
- **Proses latar belakang:** perintah yang harus terus berjalan, seperti queue worker Laravel, Horizon, Reverb, atau perintah sendiri, dijalankan dari menu Proses latar belakang dengan versi PHP website-nya, sampai 10 salinan. Prosesnya jalan lagi sendiri kalau berhenti atau server di-restart, restart setelah Git deploy, dan panel menampilkan keadaan, keluaran, serta sebabnya kalau terus berhenti. Reverb dijangkau pengunjung lewat alamat dan SSL website itu sendiri. Jatahnya diatur per paket.
- **Email:** Postfix, Dovecot, Rspamd, dan Roundcube; forwarder, catch-all, autoresponder, filter, filter spam, DKIM/SPF/DMARC otomatis, batas kirim, antrean email, dan konfigurasi otomatis aplikasi email. Halaman Lacak Email menampilkan nasib setiap email selama 30 hari terakhir (terkirim, masih dicoba, atau ditolak) dengan alasan dalam kalimat biasa dan jawaban asli server tujuan: pelanggan melihat emailnya sendiri, reseller email akun-akunnya, dan admin semuanya.
- **DNS:** PowerDNS dengan template zone (juga template sendiri per reseller), editor record, dan nameserver sendiri per reseller. DNSSEC bisa dinyalakan per domain dari halaman DNS: panel menampilkan DS record untuk registrar dan mulai kapan DS record itu aman dipasang, memeriksa langkah yang masih kurang, dan memberi notifikasi kalau tanda tangannya bermasalah. Penyebaran setiap record bisa dicek di sepuluh resolver publik, dan arah nameserver diperiksa sebelum disimpan. Bila perlu, DNS cluster: server DNS terpisah yang menjawab domain dari banyak server RAYXO, jadi DNS-nya tetap hidup saat server hosting mati.
- **File & akses:** file manager, FTP/FTPS, SFTP, SSH dalam jail dengan SSH key dan Composer, cron job. Akun yang SSH-nya menyala juga bisa memakai shell yang sama langsung di browser lewat menu Terminal, tanpa aplikasi SSH: di jail dan batas resource akun itu sendiri, tertutup otomatis saat dibiarkan 15 menit, dan langsung berhenti kalau SSH dimatikan atau akunnya di-suspend.
- **Reseller:** paket reseller dengan overselling dan batas resource per akun, akun dan paket sendiri, masuk sebagai pelanggan, pindah pemilik, branding (nama, warna, logo), dan domain login panel sendiri.
- **Batas & statistik:** kuota disk dan inode, grafik harian bandwidth, disk, CPU, dan RAM, batas CPU/RAM/proses/IO per akun (cgroups, untuk PHP, aplikasi Node.js dan Python, proses latar belakang, Redis, cron job, dan SSH), alamat IP sendiri per akun (shared atau dedicated).
- **Backup & pindahan:** backup dan restore mandiri oleh pelanggan, backup terjadwal semua akun, backup manual dan pemulihan akun yang terhapus oleh admin dan reseller, backup panel itu sendiri untuk dipulihkan di server baru beserta sertifikat SSL website-nya, salinan backup ke SFTP, FTP/FTPS, atau S3, transfer akun dari server RAYXO lain, serta impor backup cPanel dan DirectAdmin. Record DNS akun ikut di backup dan transfer; di server baru, record yang mengarah ke server lama otomatis mengarah ke server itu. Akun FTP, SSH key, redirect, folder berpassword, dan pengaturan website juga ikut, jadi akun yang dibuat lagi langsung berjalan seperti semula.
- **WHMCS:** modul server yang membuat, men-suspend, mengaktifkan lagi, menghapus, dan mengganti paket atau password akun, login ke panel tanpa password dari WHMCS, sinkron pemakaian disk dan bandwidth, dan Server Sync yang mencocokkan akun yang sudah ada di server dengan layanan di WHMCS. Unduh di [rayxopanel.com/download](https://rayxopanel.com/download/).
- **Operasional:** REST API dengan login key, notifikasi email dan Telegram, tiket bantuan dengan lampiran, pesan massal, monitor layanan dengan watchdog, process monitor, editor file konfigurasi, konfigurasi Nginx dan Apache tambahan per website (diuji dulu sebelum dipakai, bisa kembali ke sepuluh versi terakhir, dan tetap ada setelah panel di-update), riwayat login, task, dan audit log; update panel satu-klik dari panel (pilihan channel stable/beta, log langsung); deteksi config drift yang membandingkan konfigurasi yang dikelola panel dengan isi di server dan menawarkan tulis ulang.
- **Software server:** admin memasang, memperbarui, dan menghapus versi PHP (juga di luar 7.4–8.5, sejauh disediakan repo paketnya), memilih ekstensi PHP tambahan per versi (misalnya Memcached, MongoDB, IMAP, atau LDAP), menyalakan ionCube Loader, dan melihat versi software lain dari satu halaman. Rilis PHP baru diberitahukan ke admin, dan website baru dipindah ke rilis itu setelah terbukti bisa jalan dengan semua ekstensinya. Versi yang masih dipakai website tidak bisa dihapus, ekstensi yang membuat PHP gagal jalan dicabut lagi sebelum website dimuat ulang, dan pilihan itu bertahan saat panel di-update.
- **Bahasa:** panel dalam bahasa Indonesia dan English. Setiap pengguna memilih bahasanya sendiri (juga di halaman login) dan admin menentukan bahasa default server; pesan validasi, notifikasi, email, dan alert ikut bahasa penerimanya.
- **Keamanan akun:** setiap akun hosting adalah user Linux sendiri; login panel dengan 2FA atau passkey; monitor brute-force (fail2ban) yang memblokir percobaan login beruntun ke SSH, FTP, email, panel, dan WordPress, diatur dari panel (lihat blokir, buka blokir, whitelist IP); CrowdSec di halaman yang sama, yang memblokir penyerang yang sudah dikenal lewat daftar blokir bersama sebelum mereka mencoba, mati sampai dinyalakan; firewall (nftables) yang kamu kelola dari panel, mati sampai dinyalakan, dengan masa coba yang otomatis dikembalikan supaya kamu tidak terkunci; antivirus ClamAV yang kamu nyalakan dari panel untuk memindai lampiran email, file saat diakses, terjadwal, dan sesuai permintaan, dengan halaman Antivirus sendiri untuk mengelola karantina file terinfeksi (lihat asal & virusnya, pulihkan atau hapus) dan notifikasi saat virus ditemukan atau scan terjadwal gagal (tiap akun dipindai sendiri-sendiri, dan akun yang gagal dicoba sekali lagi), mati sampai dinyalakan karena database signature-nya besar di memori; pemeriksaan malware website setiap malam dengan signature Linux Malware Detect (Maldet) dan aturan RAYXO sendiri untuk webshell pendek, yang hanya melaporkan sampai kamu memindahkan filenya ke karantina atau menandainya aman; akun yang baru diimpor, ditransfer, atau dipulihkan langsung diperiksa keduanya; audit pengaturan server mingguan dengan Lynis, dengan catatan saran mana yang tidak perlu di server hosting; web application firewall ModSecurity dengan OWASP Core Rule Set yang kamu nyalakan dari panel (mode mati / deteksi-saja / aktif, bisa di-override per website, dengan log audit per domain), mati sampai dinyalakan.

<details>
<summary><strong>Screenshot lainnya</strong></summary>

<p align="center">
  <img src=".github/screenshots/user-dashboard.png" alt="Halaman depan akun hosting" width="900">
  <img src=".github/screenshots/admin-accounts.png" alt="Daftar akun hosting" width="900">
  <img src=".github/screenshots/user-domains.png" alt="Domain milik user" width="900">
  <img src=".github/screenshots/user-files.png" alt="File manager" width="900">
  <img src=".github/screenshots/user-databases.png" alt="Database milik user" width="900">
</p>

</details>

Panduan pemakaian lengkap ada di [rayxopanel.com/docs](https://rayxopanel.com/docs/).

## Cara kerja

```mermaid
flowchart LR
    browser["Browser"] -- "HTTPS :2222" --> panel["Panel web<br/>Laravel + React<br/>user non-root"]
    panel -- "Unix socket<br/>daftar aksi tertutup" --> agent["rayxod<br/>Go, root"]
    agent --> web["Nginx · Apache · PHP-FPM"]
    agent --> db["MariaDB"]
    agent --> mail["Postfix · Dovecot · Rspamd"]
    agent --> dns["PowerDNS"]
    agent --> access["Pure-FTPd · SSH · cgroups"]
```

Repo ini berisi kode sumber lengkap. Server tidak membangun apa pun: `setup.sh` mengunduh paket rilis yang sudah jadi (panel, agent, phpMyAdmin, Roundcube) dan memverifikasi tanda tangan serta checksum-nya. Composer, Node.js, dan Go untuk membangun panel hanya dipakai di mesin build.

| Bagian     | Pilihan                                                     | Alasan                                                                  |
| ---------- | ----------------------------------------------------------- | ----------------------------------------------------------------------- |
| OS         | Ubuntu 24.04 LTS dulu, Debian menyusul                      | Paling umum di provider VPS; satu OS mengurangi beban perawatan         |
| Panel web  | Laravel + Inertia + React (TypeScript, Tailwind, shadcn/ui) | Interaktif untuk file manager, editor, dan progres task                 |
| Login      | Laravel Fortify                                             | Username/email, 2FA, passkey; pendaftaran publik dimatikan              |
| Agent      | Go, satu binary, jalan sebagai root                         | Eksekusi tanpa shell, mudah dipasang                                    |
| Web server | Nginx → Apache → PHP-FPM per user                           | Cepat, dan `.htaccess` tetap jalan untuk WordPress & pelanggan pindahan |
| DNS        | PowerDNS                                                    | Ada API, DNSSEC, dan catalog zone untuk DNS cluster                     |
| Email      | Postfix + Dovecot + Rspamd + Roundcube                      | Standar industri                                                        |
| FTP        | Pure-FTPd (auth MySQL)                                      | Akun FTP virtual per domain                                             |

## Berikutnya

RAYXO 1.0.0 adalah rilis stabil pertama: seluruh target fitur sampai siap produksi sudah ada, plus beberapa fitur lanjutan yang dimajukan (Redis, ClamAV, PostgreSQL, aplikasi Node.js). RAYXO 1.1.0 menambahkan Composer untuk akun hosting dan avatar Gravatar di panel, RAYXO 1.2.0 menghadirkan panel dalam dua bahasa (Indonesia & English), RAYXO 1.3.0 menambahkan installer dan manager WordPress, RAYXO 1.4.0 menambahkan staging dan update otomatis WordPress serta installer aplikasi Laravel, RAYXO 1.5.0 membolehkan PHP website memakai `proc_open` (misalnya untuk antrean Laravel dan Composer) bila paketnya mengizinkan, RAYXO 1.6.0 menambahkan aplikasi Python (Flask, Django, FastAPI), RAYXO 1.7.0 memasukkan database PostgreSQL ke backup dan pindahan akun, RAYXO 1.8.0 menambahkan Git deploy dengan webhook, RAYXO 1.9.0 menambahkan terminal di browser, RAYXO 1.10.0 menambahkan pengelolaan versi dan ekstensi PHP dari panel, RAYXO 1.11.0 menambahkan DNS cluster, RAYXO 1.12.0 menambahkan DNSSEC, cek propagasi DNS, dan halaman depan baru, RAYXO 1.12.6 menambahkan CrowdSec, pemeriksaan malware website, dan audit server, RAYXO 1.13.0 menambahkan aturan Nginx per website dan konfigurasi tambahan dari admin, RAYXO 1.14.0 menambahkan lacak pengiriman email, RAYXO 1.15.0 menambahkan proses latar belakang seperti queue worker dan Reverb, dan RAYXO 1.16.0 memasukkan akun FTP, SSH key, redirect, dan pengaturan website ke backup dan pindahan akun. Rencana berikutnya:

| Versi | Isi                                                 |
| ----- | --------------------------------------------------- |
| Nanti | Installer aplikasi lain, multi-server, dan lainnya. |

Panel dirancang untuk menjual shared hosting (Admin → Reseller → User) di satu server; desain agent sudah disiapkan untuk multi-server.

## Bantuan

Pertanyaan dan ide di [Diskusi](https://github.com/fianbiasa/rayxo/discussions), laporan bug di [Issues](https://github.com/fianbiasa/rayxo/issues).

## Untuk pengembang

### Menjalankan secara lokal (Herd)

Panel dilayani Herd di `http://rayxo.test`. Di Mac, agent server disimulasikan (`AGENT_DRIVER=fake`) karena agent asli mengatur layanan di server Linux; cara menguji panel dengan agent asli di Mac ada di bawah.

```bash
composer install && pnpm install
cp .env.example .env && php artisan key:generate
php artisan migrate --seed      # akun demo admin, reseller, dan user (lihat database/seeders/DatabaseSeeder.php)
pnpm run build                  # atau `composer run dev` untuk mode pengembangan
```

- **SSL & versi PHP:** atur dari aplikasi Herd (Sites → `rayxo`). Setelah mengaktifkan HTTPS, ubah `APP_URL` di `.env` menjadi `https://rayxo.test`.
- **Test & pengecekan:** `php artisan test`, `vendor/bin/pint`, `vendor/bin/phpstan analyse`, `pnpm run check`, `pnpm run types:check`.

### Agent server (`agent/`, Go)

```bash
cd agent
make check     # go vet (Mac + Linux), test dengan race detector, gofmt
make build     # bin/rayxod dan bin/rayxo untuk Mac
make linux     # binary statis untuk server: bin/linux-amd64/ dan bin/linux-arm64/
```

**Uji panel dengan agent asli di Mac.** rayxod bisa jalan di macOS khusus untuk pengembangan, karena PHP-FPM Herd jalan sebagai user kamu:

```bash
agent/bin/rayxod --socket "$PWD/storage/app/rayxod.sock" --allow-user "$(whoami)" --socket-group ""
```

Lalu di `.env` set `AGENT_DRIVER=socket` dan `AGENT_SOCKET` ke path socket di atas. Kembalikan ke `AGENT_DRIVER=fake` setelah selesai. Cek cepat tanpa panel: `agent/bin/rayxo -socket storage/app/rayxod.sock ping`.

### Membuat rilis

Rilis dibuat otomatis oleh GitHub Actions (`.github/workflows/release.yml`) setiap kali tag versi di-push:

```bash
git tag v0.9.0 && git push origin v0.9.0
```

Workflow menjalankan `installer/build-release.sh`, lalu menerbitkan `setup.sh`, `rayxo-<versi>-linux-{amd64,arm64}.tar.gz`, modul WHMCS `rayxo-whmcs-<versi>.zip` (dari `whmcs/`), dan file `.sha256`-nya di [Releases](https://github.com/fianbiasa/rayxo/releases).

Untuk uji tanpa rilis: jalankan `installer/build-release.sh 0.9.0-dev` di Mac, salin isi `dist/` ke server, lalu `bash setup.sh --package rayxo-0.9.0-dev-linux-amd64.tar.gz`.

## Lisensi

Copyright (C) 2026 Zulfianto

RAYXO adalah perangkat lunak bebas di bawah [GNU Affero General Public License versi 3](LICENSE) (AGPL-3.0). Kamu boleh memakai, menyebarkan, dan mengubahnya. Kalau kamu memodifikasi RAYXO lalu menyediakannya untuk orang lain lewat jaringan, misalnya sebagai panel untuk pelanggan hosting, kode sumber versi modifikasimu juga wajib tersedia untuk mereka.
