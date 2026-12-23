<p align="center"><img src="assets/logo.png" width="140" alt="HeroProxy"></p>

# HeroProxy

[English](README.md) · [فارسی](README.fa.md) · [中文](README.zh.md) · [Русский](README.ru.md)

按应用程序分配代理的管理工具，支持 **Windows 10/11（64 位）** 和 **Linux**，使用 Go 编写，可读取 Proxifier 的 `.ppx` 配置文件。

## 安装与更新

每个版本的现成下载都在 [Releases](https://github.com/TechnoRed2026/heroproxy/releases/latest) 页面，安装脚本和应用内更新也会直接使用它们。

有新版本时，侧边栏会出现 **Update now** 按钮。也可以用下面的命令更新。

**Windows**（PowerShell）：

```powershell
irm https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.ps1 | iex
```

安装后生成的桌面快捷方式会在每次启动时更新到最新版本。

**Linux**（需要 nftables，缺少时脚本会自动安装）：

```bash
curl -fsSL https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.sh | sudo bash
```

再次运行同一命令即可更新。

## 在 Windows 上使用

启动 HeroProxy，同意管理员权限请求，然后选择 **File → Import Profile**。
Proxifier 的配置文件位于 `%APPDATA%\Proxifier4\Profiles`。请先关闭 Proxifier。

## 在 Linux 上使用

```bash
sudo heroproxy
```

在浏览器中打开它打印出的地址。地址中包含密钥，请勿分享。也可以在终端导入配置文件：

```bash
sudo heroproxy /path/to/profile.ppx
```

如需开机启动，请在界面中开启自动启动选项，按 Ctrl+C 退出，然后执行：

```bash
sudo systemctl start heroproxy
sudo heroproxy -url
```

规则按程序文件名匹配，应写 `firefox` 而不是 `firefox.exe`。

无法读取 Proxifier 加密过的密码。请在导出时关闭加密，或重新输入密码。

## 功能

- 代理：SOCKS4、SOCKS4a、SOCKS5（支持认证）、HTTPS（CONNECT）、HTTP（80 端口）
- 代理链：顺序链、故障切换、负载均衡
- 按应用程序、目标主机（通配符、范围、CIDR）和端口设置规则：直连 / 阻止 / 代理 / 代理链
- 通过代理解析 DNS，支持排除列表
- 连接列表、日志、流量图、统计、代理检测

## 防泄漏（Profile → Advanced）

| 选项 | 作用 |
| --- | --- |
| WebRTC Leak Protection（默认开启） | 丢弃 STUN 数据包，WebRTC 正是用它探测真实 IP |
| DNS and IP Leak Prevention Mode | 域名只通过代理解析，不回退到本地，并阻止发往公网的 UDP |

**如果不开启防泄漏模式，普通 UDP 流量（包括 QUIC）会以你的真实 IP 直接发出**，除非选择了某个 UDP 阻止选项。

在 Windows 上，UDP 阻止只作用于未设为直连的程序。**在 Linux 上则作用于整个系统**，且仅在启用了代理规则时生效。

请关闭浏览器的“安全 DNS”（DoH），否则会绕过 DNS 保护。开启这些保护后，语音和视频通话可能无法使用。

## 限制

- Windows 版本尚未在 Windows 设备上用真实流量测试。
- Linux 版本在隔离的网络命名空间中测试过 IPv4。IPv6 未经测试。
- Linux 版本不会接管容器和虚拟机转发的流量。
- UDP 从不经过代理。ping（ICMP）不走代理，会使用你的真实 IP。
- 从不接管到 localhost 的连接。

## Linux：网络无法恢复时

HeroProxy 停止时会删除自己的防火墙规则。如果有残留：

```bash
sudo heroproxy -cleanup
```

卸载：

```bash
sudo systemctl disable --now heroproxy
sudo rm -f /usr/local/bin/heroproxy /etc/systemd/system/heroproxy.service
sudo rm -rf /var/lib/heroproxy
```

## 从源码构建

```bash
./build.ps1                        # Windows
CGO_ENABLED=0 go build ./cmd/heroproxy   # Linux
go run ./cmd/heroproxy -demo       # preview on Linux, captures nothing
```

WinDivert © basil00，采用 LGPLv3/GPLv2 许可。由于它能够截获流量，部分杀毒软件可能会报警。
