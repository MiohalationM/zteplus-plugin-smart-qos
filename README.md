# 智能流控 · zteplus-plugin-smart-qos

> ZTEPlus 官方正式插件（MIT 协议 · 独立公开仓库 · 已上架社区插件市场）。

ZTEPlus RPKG v1/v1.1 服务插件，版本 `1.2.1`（`revision: 5`），面向 Linux ARM64 路由器。纯 Go 1.24 标准库零第三方依赖实现（已导出 `applet.Main()` 支持 `zteplus-box` 多合一运行时），静态编译，内嵌原生亮暗色离线面板。需要特权管理流量控制队列和 IPv4 `mangle` 规则，仅在自有设备上使用。

## 1.2.1 更新

- 设备选择框、规则和实时队列显示设备名称。打开或刷新列表时，插件通过 `devices:read` 按 MAC 匹配主面板的备注与主机名，不改变限速依据。
- 规则中手动填写的名称优先。留空时依次使用设备备注、主机名、DHCP 租约名或厂商。宿主接口不可用时仍可按本地租约和地址选择设备。

## 1.2.0 更新

- 「联网设备」按 MAC 设置每台设备的下载、上传和 TCP 并发上限，支持离线预设。
- 新增「仅限连接数」模式，不创建带宽队列。由其他模式切换时会撤销插件原有的整形。
- MAC 规则改为只使用当前网桥上唯一匹配的地址。设备离线或地址冲突时等待重新确认，旧版的纯 IP 规则仍按 IP 执行。

## 安装

- **一键安装（推荐）**：在 ZTEPlus Web 控制台打开 **「插件 → 探索市场」**，搜索 `smart-qos` 或「智能流控」，一键验签安装。
- **手动导入**：从本仓库 [Releases](https://github.com/MiohalationM/zteplus-plugin-smart-qos/releases/latest) 下载：
  - `smart-qos-arm64.rpkg`（独立完整版，可选复用 `zteplus-box` 共享运行时）
  - `smart-qos-1.2.1-arm64-shared.rpkg`（轻量薄壳版，依赖 ZTEPlus `>= 2.1.0` 与包含新版智能流控的 `zteplus-box >= 2.5.1`，不含独立二进制）
  - `zteplus-official-plugins.pub`（官方 Ed25519 公钥）
- **官方 Ed25519 发布者公钥**：`rpkg-v1-public 1347a70547897558af0068c33de919750521cd34cce23a25b635b5e8a6d3a925`

## 使用

安装前确认安装后 /Plugin 仍有至少 2.5 MiB 可用空间。启动服务后从 ZTEPlus 菜单进入「智能流控」。服务仅监听 `127.0.0.1:${RPKG_ADMIN_PORT:-9120}`，需通过宿主反代访问。首次启动默认关闭，不自动配置网络。

1. 只想限制并发时选「仅限连接数」。需要限速时填写实测带宽，选择仅上行或上下行。默认预留 10%，例如 50 Mbps 上行按 45 Mbps 整形。WAN 留空时选择默认路由中可用且 metric 最低的接口。多 WAN 请手动指定。LAN 默认取宿主注入的 `${RPKG_LAN_BRIDGE:-br0}`（兼容 `br-lan` 与多 VLAN 桥接）。
2. 在「联网设备」选择终端或手动填写 MAC，最多 32 条规则。上传、下载可分别填 1–2500 Mbps，TCP 并发可填 1–65535 条。各项留空或填 0 解除对应上限。下载限速需要上下行模式。只填私网 IPv4 的旧式规则可设置带宽和优先级，并发限制需要 MAC。
3. 勾选启用并保存。只有保存才会原子更新数据目录的 config.json（0600）。若保存后应用失败，面板显示错误，守护程序退避重试。默认每 15 秒检查路由、设备地址和根队列，有已启用的并发上限时约每 5 秒检查一次，整形重试最长退避 5 分钟。宿主配置通知桥时，仅在首次失败和恢复时通知。
4. 紧急清除会撤销规则、在运行目录记录暂停并关闭运行中的开关。**要跨重启保持关闭，请在开关关闭时点击保存并应用**。正常停机清理规则并保留原有设置。缓存和运行记录都在 tmpfs 中。
5. 延迟体检只在点击时向可选的 223.5.5.5 或 119.29.29.29 的 TCP 53 端口发起 6 次握手。抖动为相邻成功测量的绝对差均值。无后台测速。

## 设备上限

- **带宽**会按所选网桥的 ARP 记录解析 MAC。上行同时匹配源地址和 MAC，下行按解析出的目的 IPv4 匹配。地址变化到下一次检查之间有短暂延迟。随机 MAC 变更后需重设，固定设备建议使用固定租约。
- **并发**是采样软上限。统计 `nf_conntrack` 原方向上设备发起的 IPv4 TCP 握手与已建立连接，排除同网段目标、关闭中的连接、UDP 和 IPv6。达到阈值后只拦截新建 TCP 连接，低于阈值自动放行。两次采样之间可能短时超出。连接表不可读时尝试解除旧限制并在面板提示。
- **双 WAN** 请手动指定接口。计数汇总设备的外连 TCP，限速与新连接限制仅作用于选定出口。设备页的总连接数可能还包含 UDP 等其他记录。
- **升级** 优先使用独立包。旧版共享组件即使带有同名 applet，也不一定实现设备上限。启动、状态和清理脚本会核对 `smart-qos --limits-api` 是否返回 `1`。轻量版需要带此接口的新共享运行时，未提供时请使用独立包。

### 控制台接口

通过宿主已登录的 `/api/v1/rpkg-ui/smart-qos/api/limits` 反代访问。旧控制台可直接在插件面板中管理设备，不依赖宿主增加防火墙功能。

- `GET` 返回 `revision`、`mode`、`wan`、启停状态及 MAC 规则列表。返回的 `ip` 是实时匹配结果。状态包括 `inactive`、`waiting`、`unlimited`、`watching`、`limited` 和 `unavailable`。只有配置并发上限并成功采样时，`tcp_active` 才代表当前计数。
- 设备页通过 `/api/v1/rpkg-ui/smart-qos/#mac=02%3A00%3A00%3A00%3A00%3A01` 复用插件表单。MAC 放在 URL 片段里。插件从 `GET /api/state` 取得配置，仅合并选中设备的改动，保留其他设备、优先级和全局参数。
- 继续使用 `POST /api/config` 保存，表单把 `limits.revision` 原样放在 `If-Match`。插件在锁内检查配置是否变化。冲突返回 HTTP 409，已保存但应用异常返回 HTTP 202 和状态，旧客户端可继续不带该请求头。

## 适用边界

- 保留 FFE/NPU，只读 ffeinfo，无法判断时显示未知。硬件直通可能绕过软件队列和计数。设备限速、游戏优先和流量统计均受此限制。双向模式增加 CPU 负荷。内网未标记流量走 1:5 旁路，配置上限 2500 Mbps。
- HTB 总带宽下高、普通、后台类分别配置 35%、50%、15% 的 rate，后台 ceil 为 85%。独立限速类另分配至多 1% 的 rate，共享父类上限。存在独立类时，拥塞下各类实际保障会受竞争影响。叶子通过 NETLINK_ROUTE 尝试挂载内核 fq_codel，失败沿用默认叶子。
- 在 IPv4 `mangle FORWARD` 使用 `ZTEPLUS_QOS_UP` 和 `ZTEPLUS_QOS_DN` 操作 `0xff000000`。独立的 `ZTEPLUS_QOS_TCP` 只匹配从 LAN 到指定 WAN 的新 TCP SYN，同时校验 MAC 和源 IP。未启用本机 POSTROUTING 分类。IPv6 不做设备及协议标记，经过 WAN 树时仍受总上限约束。原厂内核缺少 `length`/`dscp`/`connbytes`/`mac`/`multiport` 等可选匹配模块时会自动降级或跳过对应增强规则，避免流控整体无法启动。游戏端口仅为启发式匹配。
- 不与其他占用上述链、最高标记字节或相同根队列的流控服务并用。清理仅删除运行记录中仍为 htb 1: 的根队列。清理超时或权限失败需检查状态后重试。插件使用专属链名，清理由停止钩子负责。

## 离线构建

准备本地 ZTEPlus 源码、兼容两仓库的 Go 工具链、C 编译器（race）、Node.js、Python 3、xz、file、tar、cksum、shasum 和 Bash。

```sh
export ZTEPLUS_ROOT=/path/to/zteplus
bash verify.sh
# 打包独立版 + 共享薄壳版（支持 --variant standalone|shared|both 与 --out-dir）
bash pack.sh --out-dir dist
```

verify.sh 禁用网络依赖下载与签名，模拟系统命令和网络探测，验证缓存、三层共享运行时调度（`RPKG_DEP_BIN` → `RPKG_BUILTIN_BOX` → `RPKG_SHARED_BOX` → 独立包）、Go race、双端验包和连续构建一致性。`pack.sh` 同时输出 `dist/smart-qos-arm64.rpkg` 与 `dist/smart-qos-1.2.1-arm64-shared.rpkg`。单独打包默认未签名。发布者可在独立发布环境为 `pack.sh` 同时指定 `RPKG_SIGN_KEY` 与 `RPKG_PUB_KEY`。

## ZTEPlus v2.1 集成

- **共享运行时调度**：`bin/run.sh` 及控制脚本按 `RPKG_DEP_BIN` → `RPKG_BUILTIN_BOX --applet` → `RPKG_SHARED_BOX` → 独立 `smart-qos.xz` 顺序解析。
- **宿主摘要上报**：配置 `RPKG_HOST_API` / `RPKG_HOST_TOKEN` 时自动异步上报脱敏运行状态（启停、模式、上下行速率与设备规则数）至 `POST /v1/summary`；旧版宿主自动静默跳过。

## 真机验收建议

先确认关闭状态下没有新增规则。仅限连接数时，确认超限不影响既有连接、其他设备和局域网互访，降到阈值以下自动放行，撤销后没有残留。分别测试 PPPoE 与 IPoE、上行饱和时的延迟、双向时 NAS 互传、单设备上限及 FFE 旁路，核对各类计数与 fq_codel 成功数。重拨后检查恢复，最后验证紧急清除、停机和卸载后原厂网络与加速状态。离线测试无法替代这些检查。
