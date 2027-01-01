# 贡献指南

## 先跑起来

### Android 客户端（主交付物）

依赖 JDK 17 与 Android SDK（platforms;android-34、build-tools;36.0.0、platform-tools），不需要 Gradle：

    export ANDROID_SDK_ROOT=$HOME/android-sdk
    cd apps/android
    ./build.sh
    adb install -r build/chelaile-open-0.3.2.apk

模拟器：

    $ANDROID_SDK_ROOT/emulator/emulator -avd chelaile -no-window -no-audio -no-boot-anim -gpu swiftshader_indirect
    adb emu geo fix 113.591965 24.813761

### Go 网关 / Web PWA

从仓库根目录使用 Go 1.26+：

    go test -race ./...
    go vet ./...

Web 源码在 `apps/web/static/`，由 Go 直接内嵌，无前端构建步骤。开发时可设置 `CHELAILE_WEB_DIR=apps/web/static`，直接从工作树提供同源页面和 `/api`。首次启动须先用 `admin-create` 初始化管理员，创建与启动使用同一个 `CHELAILE_AUTH_DB`；建议为手动冒烟使用独立临时库。包括 `/api/health` 在内的业务接口均要求有效登录会话。按 [Go 网关验证说明](docs/08-Go网关.md#验证) 构建 Go 二进制并运行 Playwright 浏览器冒烟，或用回环合成数据桩手动验证；不要直接访问真实公交源。

## 代码风格

Android：

- Java 11，不引入 AndroidX、Kotlin 或第三方运行时库；
- 所有网络请求走 core/Api，所有 JSON 解析走 core/Models；
- UI 用 ui/Ui 的 dp/卡片/按钮工具，不要硬编码像素；
- 普通 View 不要用 matchWrap 加到 LinearLayout，否则在 AT_MOST 下会撑满整卡；
- 注释写“为什么”，不写“是什么”。

Go / Web：

- 网关 HTTP 测试用 `httptest`，不依赖真实数据源。保留有界进程内 TTL/LRU 与并发请求合并。
- 浏览器直接加载同源本地 ES modules 和资源。回归应覆盖未登录拦截、一次性邀请注册、退出与账号切换、跨账号本地状态隔离、定位拒绝后手动选城、离线仅显示登录外壳和前台提醒；后台推送用另配的受信测试服务验证。
- `localStorage` 只保存按账号隔离的偏好与业务状态，不持久化精确坐标与实时数据快照。旧版共享状态和推送凭据不得自动分配给任何账号。

## 提交信息

    <type>(<scope>): <subject>

type: feat | fix | docs | refactor | test | chore
scope: android | gateway | web | docs

例：fix(android): 附近分组坐标先转 WGS-84 再查站点

## 不接受的内容

- 从原 APK 反编译得到的 smali / Java / 资源文件；
- 上游公交服务的登录、账号绑定、支付、广告、打卡接口（本部署实例的 Web 账号不属于上游账号）；
- 提高请求频率、去掉缓存、并发遍历城市的“优化”；
- 引入上游商标、图标、字体、插画；
- 任何绕过登录、付费或授权数据的改动。

## 最有价值的贡献

1. **真机兼容性报告**：Android 版本、厂商、截图、崩溃日志；尤其 Android 7–13 与国产 ROM。
2. **真实车辆样本**：白天 07:00–09:00 / 17:00–19:00 的 encryptedNearlines / encryptedLineDetail 原始响应（不要放坐标、userId、设备标识），脱敏后放 tests/fixtures。
3. **城市数据核对**：你的城市在列表里但附近线路为空？开 Issue 附 cityId + 时间 + 截图。
4. **提醒与无障碍**：通知渠道、TalkBack 标签、对比度、字号，改动小但用户感知强。

## Issue 模板要点

- 复现步骤（APK 版本 / 页面 / 输入）
- 期望 vs 实际
- cityId、时间（北京时间）、Android 版本与厂商
- 若涉及解密：只贴脱敏后的字段名，不要贴完整响应（可能含位置）

## 许可证

贡献即同意以 MIT 发布。见 LICENSE。
