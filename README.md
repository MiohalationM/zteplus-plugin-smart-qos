# 智能流控 · zteplus-plugin-smart-qos

> ZTEPlus 官方正式插件（MIT 协议 · 独立公开仓库 · 已上架社区插件市场）。

ZTEPlus RPKG v1/v1.1 服务插件，版本 `1.1.0`（`revision: 2`），面向 Linux ARM64 路由器。纯 Go 1.24 标准库零第三方依赖实现（已导出 `applet.Main()` 支持 `zteplus-box` 多合一运行时），静态编译，内嵌原生亮暗色离线面板。需要特权管理流量控制队列和 IPv4 `mangle` 规则，仅在自有设备上使用。

## 安装

- **一键安装（推荐）**：在 ZTEPlus Web 控制台打开 **「插件 → 探索市场」**，搜索 `smart-qos` 或「智能流控」，一键验签安装。
- **手动导入**：从本仓库 [Releases](https://github.com/MiohalationM/zteplus-plugin-smart-qos/releases/latest) 下载：
  - `smart-qos-arm64.rpkg`（独立完整版，可选复用 `zteplus-box` 共享运行时）
  - `smart-qos-1.1.0-arm64-shared.rpkg`（轻量薄壳版，依赖 ZTEPlus `>= 2.1.0` 与 `zteplus-box >= 2.1.0`，不含独立二进制）
  - `zteplus-official-plugins.pub`（官方 Ed25519 公钥）
- **官方 Ed25519 发布者公钥**：`rpkg-v1-public 1347a70547897558af0068c33de919750521cd34cce23a25b635b5e8a6d3a925`

## 使用

安装前确认安装后 /Plugin 仍有至少 2.5 MiB 可用空间。启动服务后从 ZTEPlus 菜单进入「智能流控」。服务仅监听 `127.0.0.1:${RPKG_ADMIN_PORT:-9120}`，需通过宿主反代访问。首次启动默认关闭，不自动配置网络。

1. 填写实测带宽，选择仅上行或双向。默认预留 10%，例如 50 Mbps 上行按 45 Mbps 整形。WAN 留空时选择默认路由中可用且 metric 最低的接口。多 WAN 请手动指定。LAN 默认取宿主注入的 `${RPKG_LAN_BRIDGE:-br0}`（兼容 `br-lan` 与多 VLAN 桥接）。
2. 可从 ARP 在线列表选择设备，租约文件用于补全名称。MAC 匹配时采用当前 ARP 地址，找不到时沿用填写的私网 IPv4。建议固定地址租约。设备匹配优先于协议分类。限速为 0 表示不独立限速。
3. 勾选启用并保存。只有保存才会原子更新数据目录的 config.json（0600）。若保存后应用失败，面板显示错误，守护程序退避重试。每 15 秒检查路由、设备地址和根队列，最长退避 5 分钟。宿主配置通知桥时，仅在首次失败和恢复时通知。
4. 紧急清除会撤销规则、在运行目录记录暂停并关闭运行中的开关。**要跨重启保持关闭，请在开关关闭时点击保存并应用**。正常停机清理规则并保留原有设置。缓存和运行记录都在 tmpfs 中。
5. 延迟体检只在点击时向可选的 223.5.5.5 或 119.29.29.29 的 TCP 53 端口发起 6 次握手。抖动为相邻成功测量的绝对差均值。无后台测速。

## 适用边界

- 保留 FFE/NPU，只读 ffeinfo，无法判断时显示未知。硬件直通可能绕过软件队列和计数。设备限速、游戏优先和流量统计均受此限制。双向模式增加 CPU 负荷。内网未标记流量走 1:5 旁路，配置上限 2500 Mbps。
- HTB 总带宽下高、普通、后台类分别配置 35%、50%、15% 的 rate，后台 ceil 为 85%。独立限速类另分配至多 1% 的 rate，共享父类上限。存在独立类时，拥塞下各类实际保障会受竞争影响。叶子通过 NETLINK_ROUTE 尝试挂载内核 fq_codel，失败沿用默认叶子。
- 仅在 mangle FORWARD 挂 ZTEPLUS_QOS_UP 和 ZTEPLUS_QOS_DN，操作 0xff000000。未启用本机 POSTROUTING 分类。IPv6 不做设备及协议标记，经过 WAN 树时仍受总上限约束。connbytes 规则无法安装时跳过大流降权，能安装时仍依赖内核连接计数。游戏端口仅为启发式匹配。
- 不与其他占用上述链、最高标记字节或相同根队列的流控服务并用。清理仅删除运行记录中仍为 htb 1: 的根队列。清理超时或权限失败需检查状态后重试。插件使用专属链名，清理由停止钩子负责。

## 离线构建

准备本地 ZTEPlus 源码、兼容两仓库的 Go 工具链、C 编译器（race）、Node.js、Python 3、xz、file、tar、cksum、shasum 和 Bash。

```sh
export ZTEPLUS_ROOT=/path/to/zteplus
bash verify.sh
# 打包独立版 + 共享薄壳版（支持 --variant standalone|shared|both 与 --out-dir）
bash pack.sh --out-dir dist
```

verify.sh 禁用网络依赖下载与签名，模拟系统命令和网络探测，验证缓存、三层共享运行时调度（`RPKG_DEP_BIN` → `RPKG_BUILTIN_BOX` → `RPKG_SHARED_BOX` → 独立包）、Go race、双端验包和连续构建一致性。`pack.sh` 同时输出 `dist/smart-qos-arm64.rpkg` 与 `dist/smart-qos-1.1.0-arm64-shared.rpkg`。单独打包默认未签名。发布者可在独立发布环境为 `pack.sh` 同时指定 `RPKG_SIGN_KEY` 与 `RPKG_PUB_KEY`。

## ZTEPlus v2.1 集成

- **共享运行时调度**：`bin/run.sh` 及控制脚本按 `RPKG_DEP_BIN` → `RPKG_BUILTIN_BOX --applet` → `RPKG_SHARED_BOX` → 独立 `smart-qos.xz` 顺序解析。
- **宿主摘要上报**：配置 `RPKG_HOST_API` / `RPKG_HOST_TOKEN` 时自动异步上报脱敏运行状态（启停、模式、上下行速率与设备规则数）至 `POST /v1/summary`；旧版宿主自动静默跳过。

## 真机验收建议

先确认关闭状态下没有新增规则。分别测试 PPPoE 与 IPoE、上行饱和时的延迟、双向时 NAS 互传、单设备上限及 FFE 旁路，核对各类计数与 fq_codel 成功数。重拨后检查恢复，最后验证紧急清除、停机和卸载后原厂网络与加速状态。离线测试无法替代这些检查。
