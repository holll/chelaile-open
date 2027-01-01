# Web/PWA 源码

直接编辑 `static/` 中的 HTML、JavaScript 和 CSS。Go 直接内嵌这些文件，部署或开发无需安装前端依赖，也没有中间产物。启动、数据源配置与离线验证见 [Go 网关文档](../../docs/08-Go网关.md)。

`static/vendor/` 内的浏览器模块固定版本，同源加载：

- [Preact 10.28.4](https://github.com/preactjs/preact/tree/10.28.4)：`preact.js`、`preact-hooks.js`、`preact-compat.js`，[MIT 许可](static/vendor/PREACT-LICENSE.txt)。
- [HTM 3.1.1](https://github.com/developit/htm/tree/3.1.1)：`htm.js`，[Apache-2.0 许可](static/vendor/HTM-LICENSE.txt)。

更新运行时时使用上游浏览器 ES module 分发文件并保留许可。修改应用源码不需要更新这些文件。
