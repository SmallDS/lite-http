# Lite HTTP

一个容器提供静态网站、GitHub 登录的中文管理面板和证书管理。Nginx 处理 HTTP/HTTPS，Go 通过 Unix Socket 接收管理请求。无数据库、Docker Socket 或业务环境变量。

[初始化](docs/screenshots/setup.png) · [概览](docs/screenshots/overview.png) · [网站](docs/screenshots/site.png) · [证书详情](docs/screenshots/certificate.png) · [手机深色版](docs/screenshots/mobile-dark.png)

## 一键启动

需要 Docker 和 Docker Compose v2 或以上。Windows 使用默认 WSL 发行版中的 Docker，确保它已启动。

**Windows** 下载并解压 [项目 ZIP](https://github.com/SmallDS/lite-http/archive/refs/heads/main.zip)，双击 `start.cmd`。容器健康后自动打开[管理面板](http://127.0.0.1:8080/admin/)。保持窗口打开，避免 WSL 空闲退出。首次设置使用下方命令获取一次性令牌。

```powershell
wsl.exe --exec docker exec lite-http lite-http setup-token
```

**Linux / WSL** 在终端执行以下命令。

```sh
git clone https://github.com/SmallDS/lite-http.git
cd lite-http
sh start.sh
```

访问[首页](http://127.0.0.1:8080/)或[管理面板](http://127.0.0.1:8080/admin/)。远程主机请按下文使用 SSH 隧道。首次设置使用 `docker exec lite-http lite-http setup-token`。

脚本优先使用本地镜像，缺失时尝试拉取 GHCR，拉取失败后自动从源码构建。重复运行会复用数据。两种脚本都支持 `--pull` 更新远程镜像，或 `--build` 重新构建当前源码。Windows 可用 `start.cmd --no-browser` 仅启动服务。停止服务可执行 `docker stop lite-http`，Windows 在命令前加 `wsl.exe --exec`。

WSL 使用命名卷 `litehttp_state`，原生 Linux 使用项目下的 `./data`。不要混用。默认仅监听宿主机回环地址 8080 和 8443，没有证书时只提供 HTTP。若构建时无法访问默认 Go 代理，可在项目目录执行 `docker build --build-arg GOPROXY=https://goproxy.cn -t lite-http:local .`，再运行启动脚本。仅使用你信任的代理。

## 初始化与恢复

1. 在可信终端查看第一次启动的容器日志。初始化令牌有效期 15 分钟，提交后即失效。不要分享日志。令牌过期、容器重启、授权取消或回调配置有误时，用下方命令重新生成。
2. 创建 [GitHub OAuth App](https://github.com/settings/applications/new)。Homepage URL 可填 `http://127.0.0.1:8080/`，Authorization callback URL 填 `http://127.0.0.1:8080/admin/callback`。复制向导中的建议值，保持浏览器访问地址、应用登记和面板配置一致。
3. 在向导输入凭据，使用预期的管理员账号登录。成功后绑定 GitHub 数字 ID。服务端使用单次 state、浏览器绑定 Cookie 和 S256 PKCE，只在换取用户 ID 时使用 access token。会话仅存内存，容器重启后重新登录。

```powershell
wsl.exe --exec docker exec lite-http lite-http setup-token
```

在 Linux 上使用 `docker exec lite-http lite-http setup-token`。新令牌会作废未完成的授权流程。初始化完成后执行该命令会临时重开 `/admin/setup`，仍须使用原管理员 GitHub ID。CLI 无法将管理员换成其他账号。令牌只在自己的终端使用。

### 远程访问与正式域名

保持回环映射，在客户端建立 SSH 隧道，再打开上述本地地址。

```sh
ssh -L 8080:127.0.0.1:8080 user@server
```

本地 HTTP 管理请求同时要求回环主机名、实际连接来自回环或 Docker 默认网关，且没有转发来源头。此限制依赖宿主机的网络隔离。不要把管理路径通过其他反向代理、隧道服务或会隐藏来源的公网端口转发到 HTTP。绝不通过公网明文提交令牌、OAuth 凭据或私钥。

独立站点可在安全初始化后把宿主机端口映射调整为 `80:80`、`443:443`。已有入口时保留回环映射，按需转发网站流量与 HTTP-01 路径。正式管理入口须由本容器终止 HTTPS，使用已绑定且有效、通过系统信任链验证的证书，不接受外部转发头声明的 HTTPS。

先签发证书，在「网站」填域名并绑定证书。保留本地会话，在 GitHub 应用中登记 `https://你的域名/admin/callback`，然后在「设置」保存同一地址，用独立浏览器窗口测试登录。确认成功后再移除旧回调。当前 [GitHub 创建文档](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/creating-an-oauth-app) 说明最多可登记 10 个回调，实际以 App 页面为准。Lite HTTP 每次仅使用一个显式回调，不依赖通配匹配或端口例外。参见 [授权码、PKCE 和回调规则](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps)。切换站点域名、停用 HTTPS 前，先将登录回调迁回可用地址。

## 网站与证书

- 「网站」可编辑两个内置模板或上传 ZIP。ZIP 最大 10 MiB，展开后最多 32 MiB、512 项。根目录须有 index.html，允许 HTML、CSS、常用位图、文本和 WOFF 字体。拒绝路径穿越、符号链接、管理路径和脚本文件。公共内容使用 sandbox CSP，禁用脚本和表单提交。仅上传可信内容。
- 「证书」可申请单域名或多个 SAN。泛域名必须用 DNS-01，若也要保护根域名，同时填写 `example.org, *.example.org`。HTTP-01 需要公网 80 可达，核对 DNS A/AAAA 及防火墙。验证路径优先于 HTTPS 跳转。
- 在「DNS」保存 Cloudflare API Token，限定目标区域，授予 Zone Read 和 DNS Edit。详见 [lego Cloudflare 说明](https://go-acme.github.io/lego/dns/cloudflare/)。首次申请建议用默认 Staging 测试，成功后取消测试模式申请正式证书。测试证书不会获得公开信任。每个 ACME 环境使用独立账号，首次注册时使用所填邮箱。
- 导入需要域名、按叶证书到签发者排列的完整 PEM 链和匹配的未加密私钥。私有 CA 需附根证书，会标为非公开信任。外部导入的证书需手动更换。
- 详情页可查看、复制和下载 cert.pem、fullchain.pem、chain.pem、privkey.pem。私钥默认折叠，ZIP 仅含这四份文件。下载后按敏感文件保存。先在「网站」解绑再删除。删除不会向 CA 吊销证书。
- 证书存放于 `/data/certs/<ID>/current/`，current 指向版本目录。供其他服务使用时只读挂载整个对应 ID 目录，保证有权读取 UID 101 的 0600 文件。外部进程需自行重载。

### 续期与排查

调度器约每 8–11 小时检查，按 ARI 建议窗口调整。ARI 不可用时在实际有效期经过约三分之二后续期。失败按 1、2、4 小时递增，最长间隔 64 小时。任务在后台运行，无需保持登录。

查看「日志」、证书详情和「概览」。HTTP-01 失败优先检查域名解析和公网 80；DNS-01 检查授权范围和 TXT 传播。遇 CA 限额时等待，不要连续提交。部署会执行 nginx -t、重载并探测配置版本，失败后尝试恢复旧配置和证书。遇回滚失败请检查磁盘、文件权限及持久卷，先保留数据再重启。

## 备份与升级

「设置」中的普通 JSON 仅备份网站设置和会话时长。恢复需现有证书及上传文件仍在本机。完整迁移请停机，备份整个 /data，保留符号链接、UID/GID 和权限。备份含 OAuth、DNS、ACME 和私钥，需加密保管，禁止提交到仓库。迁移时先还原至空卷，再启动相同版本验证。升级先备份，重建容器时沿用原卷，避免执行 down -v。

以下示例在 WSL 的 Linux 目录操作，备份路径位于当前用户的主目录。先确保目标归档不存在。

```sh
docker stop lite-http
umask 077
docker run --rm -v litehttp_state:/data:ro --entrypoint tar lite-http:local -C /data -czf - . > "$HOME/lite-http-$(date +%Y%m%d-%H%M%S).tgz"
docker start lite-http
```

## 本地验证

在 WSL 项目目录运行。生产镜像和测试镜像都无需挂载 Docker Socket。浏览器脚本使用独立容器、模拟 GitHub 和本地测试 CA，自动清理测试容器及临时卷。它会更新 docs/screenshots 下的截图，不使用真实账号。

```sh
docker run --rm -v "$PWD:/src:ro" -w /src -v litehttp-go:/go -v litehttp-build:/root/.cache/go-build golang:1.26.4-alpine3.23 sh -ec '
  test -z "$(gofmt -l cmd internal web/embed.go)"
  go vet ./...
  go test -count=1 ./...
'
docker build -t lite-http:local .
sh docker/smoke.sh
sh docker/verify-browser.sh
docker buildx build --platform linux/arm64 --load -t lite-http:arm64 .
```

## 构建与发布

PR 和 push 执行 CI。推送 main、v* 标签或手动运行发布工作流后，测试通过才会发布 linux/amd64 和 linux/arm64 镜像。默认分支更新 latest，同时提供 SHA 标签和对应的版本标签。

```sh
docker pull ghcr.io/smallds/lite-http:latest
```

查看 [Actions](https://github.com/SmallDS/lite-http/actions) 和 [GHCR 镜像](https://github.com/SmallDS/lite-http/pkgs/container/lite-http)。私有包需要读取权限。项目许可证待所有者决定。
