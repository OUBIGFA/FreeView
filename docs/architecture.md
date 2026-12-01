# FreeView 架构与改动边界

FreeView 是一个 Go/nsgo Windows 应用。界面线程持有可变状态，后台任务只计算结果，再通过 `Scope.Post` 回传。模块按实际职责组织，不增加插件框架、服务容器或通用任务平台。

## 文件职责

| 改动主题 | 主要入口 | 边界与验证 |
| --- | --- | --- |
| 应用与窗口 | `cmd/freeview/main.go`、`windows.go`、`viewer.go` | 启动、窗口状态、主界面组合；窗口验收必须使用私有桌面 |
| 界面规范与看图操作 | `cmd/freeview/design.go`、`lightbox.go`、`docs/ui-design.md` | 共享配色、悬停动效与浮层避让；操作条持有悬停、焦点与过渡状态，复用现有动作，不创建图片读取任务 |
| 加载与缓存 | `cmd/freeview/loading.go` | 打开目录、合并读取、文件与解码缓存淘汰、六个显示层的交接与方向预读；`loading_test.go`、`lifecycle_test.go`、`app_test.go` |
| 输入与命令 | `commands.go`、`actions.go`、`menus.go` | 快捷键、动作分派、菜单共用同一动作定义；`menus_test.go` |
| 几何与画质 | `geometry.go`、`quality.go` | 缩放、坐标、色彩转换、平滑显示；像素运算交给内部模块 |
| 动图 | `animation.go`、`internal/anim/` | 界面负责播放时钟；内部模块负责解码、合成、内存预算 |
| 鸟瞰图与缩略图 | `navigator.go`、`filmstrip.go`、`internal/thumbs/` | 鸟瞰图随显示图片失效，缩略图请求随目录失效 |
| 信息 | `details.go`、`internal/meta/`、`internal/livephoto/` | 打开信息层后才读取元数据；LIVP 看图只取静态图，导出时才取视频 |
| 文件操作 | `fileactions.go`、`internal/fileops/` | 操作绑定发起时的文件和目录；结束后不改变另一个目录；不覆盖已有目标 |
| 设置 | `preferences.go`、`internal/settings/` | 界面按事件顺序保存快照；存储层串行替换并使用独立临时文件 |
| 设计文件预览 | `designpreview.go`、`internal/designpreview/`、`internal/thumbs/provider_windows.go` | 应用预览默认关闭；子进程复用固定上游 DLL，受两线程后台队列与取消控制；原版 MSI、Ghostscript 仅由安装按钮启动 |
| 资源管理器状态与角标 | `designshell.go`、`internal/designpreview/shell_windows.go`、`overlay_windows.go` | 后台只读实际关联；角标按扩展名显式修改并保存原值，恢复保留外部更改；`shellSeq` 丢弃过期查询，不参与图片加载 |
| 更新与安装器 | `updates.go`、`internal/update/`、`tools/build_installer.py` | 更新协议、下载校验、随包许可分别验证；构建不等于发布 |
| Windows 适配 | `internal/winmouse/`、各 `*_windows.go` | 原生接口和临时兼容代码留在适配边界；打开图片的一次性激活在窗口线程完成，前台窗口已改变时丢弃请求 |

表中未带目录的 Go 文件均位于 `cmd/freeview/`。`extras.go` 只持有增强功能的公共状态、生命周期和后台入口。

## 依赖方向

- `cmd/freeview` 组合内部模块；内部模块不反向引用应用入口
- `catalog` 依赖 `picture` 提供的格式列表，`picture` 依赖 `livephoto` 读取 LIVP；`thumbs` 依赖 `resample`
- `picture` 使用 nsgo 的 SVG 解析器，因此 `internal` 不等同于完全独立于 nsgo；不为消除这一必要依赖复制解析器
- `settings`、`update`、`fileops`、`anim`、`meta` 和 `colorprofile` 各自拥有数据规则；界面负责本地化、确认和结果展示

## 异步状态约定

1. `openSeq` 决定哪次目录打开可以提交结果；较早请求不能覆盖较晚请求
2. `loadSeq` 决定当前图片选择；同一路径的预读与显示请求共用一个读取任务，同时最多读取两个文件
3. `shown.cat` 记录屏幕上图片的真实目录；新目录加载期间，旧图片的文件操作仍指向旧文件
4. `ready` 区分“已解码”与“只是源字节相同”；未解码的隐藏显示层不能提前呈现。最多六个显示层保留原生解码结果，按浏览方向预读后续两张及反向一张；同时最多两个隐藏层预解码，选择待解码时暂停新增预解码。动图和像素超过文件缓存上限 1/4 的图片不预解码
5. 文件与解码缓存优先淘汰未看过的预读，保留最近实际显示的图片；当前预读窗口的文件仅在字节预算允许时保留。解码层按宽 × 高 × 4 计费，上限为文件预算与 768 MiB 的较小值；当前图与用户选中的图可暂时超出，不能为预算闪空画面。此值不包含 Direct2D 的 GPU 副本，也不是进程内存上限
6. `extras.work` 随图片更新而取消；`thumbWork` 随目录更新而取消；取消队列中未开始的工作，已运行的系统解码完成后丢弃过期结果
7. 增强功能共用最多两个低优先级工作线程；内部重采样不得另开全机线程。手动复制图片的编码保留用户发起时的源图
8. 缓存、进行中的读取和缩略图失效由 `loading.go` 的 `forget` 统一处理；不要在功能文件里单独删除缓存键

## 并行改动的约定

任务应按上表划分文件所有权。只有涉及公共状态或生命周期时才修改 `viewer`、`extras` 和 `loading.go`，这类修改由一个集成者合并。不要为了并行而各自复制动作表、配置规范化或缓存逻辑。

新增行为先补相邻的行为测试。迭代中只运行受影响用例；收敛后按 [AGENTS.md](../AGENTS.md) 执行全部检查、私有桌面验收、提交推送和测试安装器构建。更换显示路径需要用预编译的新旧程序交替测量。
