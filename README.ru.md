<p align="center"><img src="assets/logo.png" width="140" alt="HeroProxy"></p>

# HeroProxy

[English](README.md) · [فارسی](README.fa.md) · [中文](README.zh.md) · [Русский](README.ru.md)

Менеджер прокси для отдельных приложений для **Windows 10/11 (64 бита)** и **Linux**, написан на Go. Читает профили Proxifier `.ppx`.

## Установка и обновление

Готовые сборки каждой версии лежат на странице [Releases](https://github.com/TechnoRed2026/heroproxy/releases/latest); установщик и обновление в программе используют их.

Когда выходит новая версия, в боковой панели появляется кнопка **Update now**. Обновиться можно и командами ниже.

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.ps1 | iex
```

Созданный ярлык на рабочем столе обновляет программу до последней версии при каждом запуске.

**Linux** (нужен nftables; если его нет, скрипт установит):

```bash
curl -fsSL https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.sh | sudo bash
```

Для обновления выполните ту же команду ещё раз.

## Использование в Windows

Запустите HeroProxy, подтвердите запрос прав администратора, затем **File → Import Profile**.
Профили Proxifier лежат в `%APPDATA%\Proxifier4\Profiles`. Сначала закройте Proxifier.

## Использование в Linux

```bash
sudo heroproxy
```

Откройте в браузере напечатанный адрес. В нём есть секретный токен, не передавайте его никому. Импорт профиля из терминала:

```bash
sudo heroproxy /path/to/profile.ppx
```

Чтобы запускать при загрузке, включите автозапуск в интерфейсе, нажмите Ctrl+C, затем:

```bash
sudo systemctl start heroproxy
sudo heroproxy -url
```

Правила сравниваются с именем файла программы: пишите `firefox`, а не `firefox.exe`.

Пароли, зашифрованные Proxifier, прочитать нельзя. Экспортируйте профиль без шифрования или введите пароли заново.

## Возможности

- Прокси: SOCKS4, SOCKS4a, SOCKS5 (с логином), HTTPS (CONNECT), HTTP (порт 80)
- Цепочки: простая, с резервированием, с балансировкой нагрузки
- Правила по приложению, узлу (маски, диапазоны, CIDR) и порту: напрямую / блокировать / прокси / цепочка
- DNS через прокси, список исключений
- Список соединений, журнал, график трафика, статистика, проверка прокси

## Защита от утечек (Profile → Advanced)

| Параметр | Что делает |
| --- | --- |
| WebRTC Leak Protection (включено по умолчанию) | Отбрасывает STUN, с помощью которого WebRTC узнаёт ваш настоящий адрес |
| DNS and IP Leak Prevention Mode | Разрешает имена только через прокси и блокирует UDP в интернет |

**Без режима защиты от утечек обычный UDP (включая QUIC) уходит напрямую с вашим настоящим адресом**, если не выбрана одна из блокировок UDP.

В Windows блокировка UDP касается программ без правила «напрямую». **В Linux она действует на всю систему**, и только пока включено правило с прокси.

Отключите «безопасный DNS» (DoH) в браузере, иначе он обходит защиту DNS. С этой защитой голосовые и видеозвонки могут не работать.

## Ограничения

- Версия для Windows ещё не проверена на реальном трафике на компьютере с Windows.
- Версия для Linux проверена по IPv4 в изолированных сетевых пространствах имён. IPv6 не проверялся.
- В Linux не перехватывается трафик контейнеров и виртуальных машин.
- UDP никогда не идёт через прокси. Ping (ICMP) тоже, он использует ваш настоящий адрес.
- Соединения с localhost не перехватываются.

## Linux: если сеть не восстановилась

При остановке HeroProxy удаляет свои правила файрвола. Если они остались:

```bash
sudo heroproxy -cleanup
```

Удаление:

```bash
sudo systemctl disable --now heroproxy
sudo rm -f /usr/local/bin/heroproxy /etc/systemd/system/heroproxy.service
sudo rm -rf /var/lib/heroproxy
```

## Сборка из исходников

```bash
./build.ps1                        # Windows
CGO_ENABLED=0 go build ./cmd/heroproxy   # Linux
go run ./cmd/heroproxy -demo       # preview on Linux, captures nothing
```

WinDivert © basil00, лицензия LGPLv3/GPLv2. Антивирусы иногда ругаются на него, потому что он перехватывает трафик.
