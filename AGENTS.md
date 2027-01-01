# AGENTS.md

## 项目定位

- `apps/android/` 是独立的原生公交客户端，包名 `org.chelaileopen.app`，最低 Android 7（API 24），目标 SDK 34。Web/PWA 与 Android 不要求功能完全等价。
- `cmd/chelaile/` 是 Go/Gin 入口，`internal/gateway/` 负责 `/api` 路由，`internal/chelaile/` 是真实协议客户端，`internal/transit/` 提供数据契约、缓存与数据源实现，`internal/webui/` 同源托管 Web 页面与静态资源。`apps/web/static/` 是由 Go 直接内嵌的 PWA 源码，浏览器执行本地 ES modules，无前端构建。
- 先看 `README.md`、`CONTRIBUTING.md`、`docs/05-路线图与已知问题.md`；历史说明可能落后于当前代码或 PR，遇到出入以源码和测试为准。

## 修改边界

- Android 不使用 Gradle、Kotlin、AndroidX 或第三方运行时库。网络访问集中在 `core/Api.java`，响应解析集中在 `core/Models.java`；`App.java` 管理偏好、工作线程、收藏和线路缓存，`MainActivity.java` 管理页面栈和权限。
- UI 在 `ui/`，优先用 `Ui` 的 dp、卡片和按钮工具；普通 View 不要在 `LinearLayout` 中滥用 `matchWrap`。距离、时间、站序等纯逻辑优先独立测试。位置权限被拒时保留手动选城路径。
- `data/HistoryStore.java` 是本机历史到站，`service/ReminderService.java` 是前台提醒服务。改动时区分本机样本、预测与实时状态，不为缺失数据制造默认值。
- Web 资源在同源本地提供，不依赖 CDN。网页由用户点击定位按钮发起定位，拒绝后可手动选城；精确坐标只留在页面内存，仅附近查询和城市反查需要时发送给同源网关。`localStorage` 仅保留偏好和业务状态，不保留精确坐标或实时数据快照。
- 默认使用合成数据或明确授权的数据源验证，不跑真实数据源的联调，不绕过访问控制或加密保护，不扩大请求频率、取消缓存或批量遍历城市；不提交精确位置、用户/设备标识、密钥、第三方 APK 或提取产物。代码的 MIT 许可不等于数据使用或转发授权。

## 验证

- Android：使用 JDK 17（编译目标 Java 11）、`zip`、Android SDK `platforms;android-34`、`build-tools;36.0.0` 和 `platform-tools`。设置 `ANDROID_SDK_ROOT` 后，从仓库根目录执行 `bash apps/android/build.sh`。构建产物在 `apps/android/build/`；默认签名仅供本地测试。
- Android 离线回归：完成构建后运行 `bash tests/android/nearby-direction.sh`、`bash tests/android/station-lookup.sh`（宿主 JVM），或 `bash tests/android/update.sh`（需连接模拟器或设备）。UI / 生命周期问题另做设备冒烟验证，区分编译通过和实际行为通过。
- Go：用 Go 1.26+，执行 `go test -race ./...` 和 `go vet ./...`；测试 HTTP 上游用 `httptest`，不要连真实公交源。网关默认使用 `chelaile` 真实数据源；浏览器验证之前先将网关指向回环离线桩。
- Web：直接修改 `apps/web/static/`，无需前端构建。用 `CHELAILE_WEB_DIR=apps/web/static go run ./cmd/chelaile` 可从工作树提供静态文件；按 `docs/08-Go网关.md` 配置离线验证的数据源，并检查同源页面、PWA 和 `/api`。
- 修复 issue 前先核对上游状态、关联 PR 与当前提交，避免重复实现。保持改动最小，记录复现方式、回归用例和未验证项。不要把本地构建产物、签名或依赖目录加入 Git。
