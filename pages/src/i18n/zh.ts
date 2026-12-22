// 中文文案（默认语言，/ 路径）。命令与版本号留在组件中，这里只放 prose。
const zh = {
  locale: 'zh-CN',
  altPath: '/en/',
  altLabel: 'English',
  meta: {
    title: '闪灵速递 Soulink — 将你的 AI 闪光点，一键分享给朋友',
    desc: 'Soulink（闪灵速递）是开源的内网穿透工具：支持浏览器 OIDC 登录（推荐）与免登录 guest 临时分享，一条命令把本地端口变成公网 HTTPS 地址。',
  },
  nav: { brand: '闪灵速递 Soulink', quickstart: '快速上手', features: '特性', tiers: '等级', faq: 'FAQ', github: 'GitHub', theme: '切换主题' },
  hero: {
    badge: 'OIDC 登录 · 自动续期 · 免登录也可用',
    titleA: '将你的 AI 闪光点，',
    titleB: '一键分享给朋友',
    sub: '浏览器授权一次，解锁固定域名与更高配额；不登录也能一条命令临时上线，把本地运行的 AI 应用与服务分享给朋友。',
  },
  features: {
    title: '特性',
    items: [
      { t: 'OIDC 登录（推荐）', d: '浏览器授权码 + PKCE 登录，access token 临期自动续期，无需手工管理令牌。' },
      { t: '固定域名与更高配额', d: '登录后可指定子域名（如 myapp.tunnel.soulink.cam），解锁更高并发与流量额度。' },
      { t: '免登录 guest', d: '不注册也能直接 soulink http 3000，随机域名立即可用，适合临时演示与调试。' },
      { t: '单二进制', d: 'Go 编写、零依赖，macOS / Linux / Windows 全平台，一条命令安装。' },
      { t: '凭据安全', d: '登录凭据保存在权限 0600 的文件中，refresh token 自动轮换，logout 吊销并清理本地文件。' },
      { t: '客户端开源', d: 'MIT 协议，客户端在 GitHub 完全开源，行为透明可审计。' },
    ],
  },
  quickstart: {
    s1t: '1. 安装',
    copy: '复制',
    copied: '已复制 ✓',
    s1note: '脚本会自动尝试镜像加速；下载慢也可显式指定镜像：',
    winZip: '也可以从 Releases 下载 zip 解压即用。',
    s2t: '2. 登录账号（推荐）',
    s2d: '通过浏览器完成 OIDC 授权；登录后自动记录服务入口并管理令牌续期：',
    oidcNote: '默认身份服务 https://auth.soulink.cam；等价命令 soulink login。',
    s3t: '3. 分享本地服务',
    s3d: '把本地 3000 端口分享给朋友，登录后可指定固定子域名：',
    consoleHint: '控制台 UI（查看隧道、实时用量与配额）：',
    s4t: '4. 不登录也能用（guest）',
    s4d: '不注册、不登录，直接运行即可获得随机域名：',
    guestNote: 'guest 隧道限时回收、共享并发与带宽并有流量配额，只能指向本机回环地址；需要固定域名或更高配额请先登录。',
  },
  tiers: {
    title: '等级与配额',
    desc: '免登录 guest 开箱即用；登录账号解锁固定域名与更高配额。',
    cols: ['等级', '域名', '并发隧道', '限速', '流量限额'],
    rows: [
      ['guest（免登录）', '随机域名，4 小时回收', '全站共享 20 条', '256 KB/s 共享', '200 MB/日·条'],
      ['free', '自定义域名', '3 条（随机 ≤ 2）', '512 KB/s', '100 MB/日 · 1 GB/月'],
      ['pro', '可预留 3 个固定域名', '10 条', '1 MB/s', '5 GB/日 · 100 GB/月'],
      ['max', '可预留 10 个固定域名', '50 条', '5 MB/s', '100 GB/日 · 1 TB/月'],
    ],
    note: '以上为当前默认配额，实际以控制台显示为准。',
  },
  faq: {
    title: '常见问题',
    items: [
      {
        q: '什么是 OIDC 登录？和旧 token 方式有什么区别？',
        a: '执行 <code>soulink auth login</code> 会打开浏览器登录身份服务（默认 <code>https://auth.soulink.cam</code>），走授权码 + PKCE，并自动刷新令牌、记录 Tunnel 入口。旧式 <code>soulink config set token</code> 仍可用于 CI 或脚本。',
      },
      {
        q: '不登录能用吗？有什么限制？',
        a: '可以。免登录走 guest 通道：随机域名（<code>xxx.tunnel.soulink.cam</code>）、4 小时回收、全站共享并发与带宽、每条隧道日流量 200 MB，且只能指向本机回环地址。需要固定域名或更高配额时执行 <code>soulink auth login</code>。',
      },
      {
        q: '控制台在哪里？',
        a: '控制台 UI：<a href="https://tunnel.soulink.cam" target="_blank" rel="noopener">https://tunnel.soulink.cam</a>。登录后可查看隧道列表、实时用量与当前配额。',
      },
      {
        q: '登录过期、换机器或如何退出登录？',
        a: 'access token 临期会自动刷新；如 refresh token 也过期或被吊销，重新执行 <code>soulink auth login</code> 即可。执行 <code>soulink auth logout</code> 会吊销 refresh token 并删除本地凭据文件。',
      },
      {
        q: '访问时报「Host 不被允许」「Origin 不被允许」之类的 403？',
        a: '这是你本地服务自己的请求头白名单：隧道把访客的 Host、Origin（公网域名）原样转发给了本地服务，而它只认回环地址。注意：Vite 等工具构建的页面用 <code>&lt;script type="module"&gt;</code> 加载 JS，浏览器对这类请求强制带 Origin——典型症状就是页面能开但 JS/CSS 全 403。两种解法：在本地服务设置里放行你的隧道域名；或开隧道时加 <code>--rewrite-host</code>，把 Host 改写成目标地址（如 <code>127.0.0.1:3000</code>）并删除 Origin/Referer：<code>soulink 3000 --rewrite-host</code>。隧道下页面与资源同源，不依赖这两个头。',
      },
      {
        q: '支持 WebSocket 吗？',
        a: '支持。隧道传输原始字节流，WebSocket 升级流量天然透明穿透，无需任何配置。',
      },
      {
        q: '能分享局域网里另一台机器的服务吗？',
        a: '可以。登录用户的隧道可指向任意内网地址：<code>soulink http 192.168.1.10:8080</code>。guest 隧道出于安全只允许本机回环地址。',
      },
      {
        q: '下载安装失败或很慢？',
        a: "安装脚本内置镜像自动回落：直连 GitHub 失败会依次尝试内置镜像，全程 sha256 校验。也可显式指定镜像：<code>SOULINK_GITHUB_MIRROR=gh-proxy.com</code>（Windows：<code>$env:SOULINK_GITHUB_MIRROR='gh-proxy.com'</code>）。Windows 还可以直接从 Releases 下载 zip。",
      },
      {
        q: '超过配额会怎样？',
        a: '达到日/月流量限额后隧道暂停服务，次日/次月自动恢复。控制台可实时查看用量。',
      },
      {
        q: '我的流量安全吗？',
        a: '访客到你的服务全程 HTTPS / wss 加密。需要说明：TLS 在 Tunnel 边缘终止，运营方技术上可见转发明文——这是所有中转式隧道服务的共同特性（ngrok 同）。Tunnel 服务端暂不开源，敏感场景请谨慎评估。',
      },
      {
        q: '域名会一直有效吗？',
        a: 'guest 随机域名 4 小时回收；登录用户的自定义域名长期有效。客户端断线自动指数退避重连，重连后尽量保留原域名。',
      },
    ],
  },
  footer: {
    tagline: '开源内网穿透，一条命令上线。',
    links: '链接',
    github: 'GitHub',
    releases: 'Releases',
    console: '控制台',
    license: 'MIT License',
  },
};
export default zh;
