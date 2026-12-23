<div dir="rtl">

<p align="center"><img src="assets/logo.png" width="140" alt="HeroProxy"></p>

# HeroProxy

[English](README.md) · [فارسی](README.fa.md) · [中文](README.zh.md) · [Русский](README.ru.md)

مدیر پراکسی برای هر برنامه، برای **ویندوز ۱۰ و ۱۱ (۶۴ بیتی)** و **لینوکس**، نوشته‌شده با Go. پروفایل‌های `.ppx` نرم‌افزار Proxifier را می‌خواند.

## نصب و به‌روزرسانی

دانلود آماده‌ی هر نسخه در صفحه‌ی [Releases](https://github.com/TechnoRed2026/heroproxy/releases/latest) قرار دارد و نصب‌کننده و به‌روزرسان هم از همان استفاده می‌کنند.

وقتی نسخهٔ جدیدی منتشر شود، دکمهٔ **Update now** در نوار کناری برنامه ظاهر می‌شود. با دستورهای زیر هم می‌توانید به‌روزرسانی کنید.

**ویندوز** (در PowerShell):

</div>

```powershell
irm https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.ps1 | iex
```

<div dir="rtl">

میان‌بری که روی دسکتاپ ساخته می‌شود، در هر بار اجرا برنامه را به آخرین نسخه به‌روز می‌کند.

**لینوکس** (به nftables نیاز دارد و اگر نصب نباشد، اسکریپت نصبش می‌کند):

</div>

```bash
curl -fsSL https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.sh | sudo bash
```

<div dir="rtl">

برای به‌روزرسانی همین دستور را دوباره اجرا کنید.

## استفاده در ویندوز

برنامه را اجرا کنید، درخواست دسترسی Administrator را بپذیرید و سپس از **File → Import Profile** پروفایل را وارد کنید.
پروفایل‌های Proxifier در `%APPDATA%\Proxifier4\Profiles` هستند. ابتدا Proxifier را ببندید.

## استفاده در لینوکس

</div>

```bash
sudo heroproxy
```

<div dir="rtl">

آدرسی را که چاپ می‌شود در مرورگر باز کنید. این آدرس یک توکن محرمانه دارد، آن را به کسی ندهید. وارد کردن پروفایل از ترمینال:

</div>

```bash
sudo heroproxy /path/to/profile.ppx
```

<div dir="rtl">

برای اجرا هنگام روشن شدن سیستم، گزینهٔ اجرای خودکار را در برنامه فعال کنید، Ctrl+C بزنید و سپس:

</div>

```bash
sudo systemctl start heroproxy
sudo heroproxy -url
```

<div dir="rtl">

قانون‌ها با نام فایل برنامه تطبیق داده می‌شوند، پس `firefox` بنویسید نه `firefox.exe`.

رمزهایی که Proxifier رمزنگاری کرده قابل خواندن نیستند. پروفایل را بدون رمزنگاری خروجی بگیرید یا رمزها را دوباره وارد کنید.

## امکانات

- پراکسی‌ها: SOCKS4، SOCKS4a، SOCKS5 (با نام کاربری و رمز)، HTTPS (CONNECT)، HTTP (پورت ۸۰)
- زنجیره‌ها: ساده، جایگزین در صورت خرابی، تقسیم بار
- قانون بر اساس برنامه، مقصد (wildcard، بازه، CIDR) و پورت: مستقیم / مسدود / پراکسی / زنجیره
- DNS از داخل پراکسی و فهرست استثنا
- فهرست اتصال‌ها، گزارش، نمودار ترافیک، آمار و تست پراکسی

## جلوگیری از نشت (Profile → Advanced)

| گزینه | کار |
| --- | --- |
| WebRTC Leak Protection (پیش‌فرض روشن) | بسته‌های STUN را که WebRTC با آن‌ها IP واقعی شما را پیدا می‌کند دور می‌ریزد |
| DNS and IP Leak Prevention Mode | نام‌ها فقط از داخل پراکسی تبدیل می‌شوند و UDP به سمت اینترنت مسدود می‌شود |

**بدون حالت Leak Prevention، ترافیک معمولی UDP (از جمله QUIC) مستقیم و با IP واقعی شما خارج می‌شود**، مگر اینکه یکی از گزینه‌های مسدود کردن UDP را انتخاب کنید.

در ویندوز مسدود کردن UDP روی برنامه‌هایی اعمال می‌شود که قانون مستقیم ندارند. **در لینوکس روی کل سیستم اعمال می‌شود**، آن هم فقط وقتی یک قانون پراکسی فعال باشد.

گزینهٔ Secure DNS (یا DoH) را در مرورگر خاموش کنید، وگرنه محافظت DNS را دور می‌زند. با روشن بودن این گزینه‌ها ممکن است تماس صوتی و تصویری کار نکند.

## محدودیت‌ها

- نسخهٔ ویندوز هنوز با ترافیک واقعی روی ویندوز آزمایش نشده است.
- نسخهٔ لینوکس در محیط شبکهٔ ایزوله و فقط با IPv4 آزمایش شده است. IPv6 آزمایش نشده.
- در لینوکس ترافیک کانتینرها و ماشین‌های مجازی گرفته نمی‌شود.
- UDP هرگز از پراکسی رد نمی‌شود. ping (ICMP) از پراکسی عبور نمی‌کند و IP واقعی شما را نشان می‌دهد.
- اتصال به localhost هرگز گرفته نمی‌شود.

## لینوکس: اگر اینترنت قطع ماند

برنامه هنگام توقف قانون‌های فایروال خود را پاک می‌کند. اگر باقی ماندند:

</div>

```bash
sudo heroproxy -cleanup
```

<div dir="rtl">

حذف برنامه:

</div>

```bash
sudo systemctl disable --now heroproxy
sudo rm -f /usr/local/bin/heroproxy /etc/systemd/system/heroproxy.service
sudo rm -rf /var/lib/heroproxy
```

<div dir="rtl">

## ساخت از کد

</div>

```bash
./build.ps1                        # Windows
CGO_ENABLED=0 go build ./cmd/heroproxy   # Linux
go run ./cmd/heroproxy -demo       # preview on Linux, captures nothing
```

<div dir="rtl">

WinDivert متعلق به basil00 و تحت مجوز LGPLv3/GPLv2 است. برخی آنتی‌ویروس‌ها به دلیل توانایی آن در گرفتن ترافیک، به آن هشدار می‌دهند.

</div>
