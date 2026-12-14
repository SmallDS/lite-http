# Lite HTTP 界面规范

参考 VoltAgent 的 [Vercel-inspired 设计分析](https://github.com/VoltAgent/awesome-design-md/blob/f263c872e7ca1d41581cfee762df0017ce9018cc/design-md/vercel/DESIGN.md)，版本 alpha，提交 f263c872e7ca1d41581cfee762df0017ce9018cc，[上游 MIT 许可](https://github.com/VoltAgent/awesome-design-md/blob/f263c872e7ca1d41581cfee762df0017ce9018cc/LICENSE)。这是第三方分析。项目独立设计，不使用品牌素材或远程字体。

- 系统无衬线字体，标题 26–32px / 600，正文 14px，技术值用 12–14px 等宽字体。采用 4px 间距基准，6px 控件圆角，10px 区块圆角，1px 中性边线。
- 浅色用白底、浅灰工作区和近黑文字，深色反转层次。默认跟随系统，允许切换。主按钮用高反差实色。绿色、琥珀色和红色用于有文字的状态。
- 紧凑水平导航，当前页面下划线，标题与主操作同行。以结构化行和留白区分信息。移动端表格转列表，PEM 独立滚动。所有表单有标签、可见焦点和操作反馈。
- 原生 HTML、CSS 变量与 JS。后台和公共模板分离。仅展示真实状态。隐藏私钥直到用户主动查看。
