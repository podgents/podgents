package v1

// This file freezes the prototype v2 animation parameters and triggers as the shared baseline.
// These values are the frozen contract. Any simplification, parameter change, or removal
// requires product sign-off and a matching prototype update; implementations may use different
// techniques (CSS/WAAPI/Canvas), but the visible result must not change.
//
// Hard constraints:
//   - Animations are driven by real events; the prototype's demo setTimeout, fake countdowns,
//     and simulated progress must not enter production logic.
//   - Never delay a real result, drop a new state, or keep showing finished work just to let an
//     animation play out.
//   - Under reduced motion, keep text labels and badge icons so state stays recognizable.

// Easing tokens map one-to-one to the prototype's CSS variables.
const (
	EasingEase        = "ease"
	EasingEaseInOut   = "ease-in-out"
	EasingEaseIn      = "ease-in"
	EasingTokenBase   = "var(--ease)"   // cubic-bezier(.2,.8,.2,1)
	EasingTokenSpring = "var(--spring)" // cubic-bezier(.34,1.56,.64,1)
)

// AnimationSpec holds the frozen parameters for one animation.
type AnimationSpec struct {
	ID      string `json:"id"`
	Purpose string `json:"purpose"`
	// Keyframes is the CSS keyframe name used by this animation, for item-by-item comparison
	// with the stylesheet.
	Keyframes  string `json:"keyframes,omitempty"`
	DurationMS int    `json:"duration_ms"`
	DelaysMS   []int  `json:"delays_ms,omitempty"`
	Easing     string `json:"easing"`
	Iteration  string `json:"iteration"` // infinite | once
	// Sequence describes the order formed by keyframe percentages, so it isn't mistaken for
	// animation-delay.
	Sequence string `json:"sequence,omitempty"`
	// Trigger is the real event or user interaction that enters this animation; empty means
	// interaction-only.
	Trigger string      `json:"trigger"`
	EnterOn []EventType `json:"enter_on,omitempty"`
	ExitOn  string      `json:"exit_on"`
	// ReducedMotion is the fallback under reduced motion; it must keep state-identifying
	// information.
	ReducedMotion string `json:"reduced_motion"`
	// AlsoUsedBy lists non-presence state displays that reuse the same animation (e.g. round
	// silence reuses gent.silent), so consumers don't think that event is also an Agent entry
	// condition.
	AlsoUsedBy []string `json:"also_used_by,omitempty"`
}

var animationSpecs = []AnimationSpec{
	{
		ID: "gent.idle", Purpose: "待命，只有眨眼与悬停时石片微分离",
		Keyframes:  "blink",
		DurationMS: 5200, Easing: EasingEase, Iteration: "infinite",
		Trigger: "无执行事件", ExitOn: "出现该 Agent 的执行或结果事件",
		ReducedMotion: "关闭眨眼，保留静态表情与\"待命\"文字",
	},
	{
		ID: "gent.thinking", Purpose: "思考中：天线脉冲 + 眼神漂移",
		Keyframes:  "tip-pulse + look",
		DurationMS: 1200, DelaysMS: []int{0}, Easing: EasingEaseInOut, Iteration: "infinite",
		Sequence: "look 3s 与 tip-pulse 1.2s 并行，不串行等待",
		Trigger:  "run.started（尚无可见工具调用）", EnterOn: []EventType{EventRunStarted},
		ExitOn:        "出现 tool_call/tool_result 或执行终态",
		ReducedMotion: "关闭脉冲与漂移，保留思考角标 + 文字",
	},
	{
		ID: "gent.working", Purpose: "处理中：四块石片依次波动",
		Keyframes:  "wave0..wave3",
		DurationMS: 1100, DelaysMS: []int{0, 140, 280, 420}, Easing: EasingEaseInOut, Iteration: "infinite",
		Trigger: "run.progress phase=tool_call/tool_result", EnterOn: []EventType{EventRunProgress},
		ExitOn:        "执行终态",
		ReducedMotion: "关闭波动，保留处理角标 + 工具名",
	},
	{
		ID: "gent.done", Purpose: "说完了：跳跃 + 回弹",
		Keyframes:  "hop",
		DurationMS: 2600, Easing: EasingTokenSpring, Iteration: "infinite",
		Sequence: "关键帧 70/78/86/92% 形成单次跳跃节奏，非匀速循环",
		Trigger:  "run.succeeded 且产出了可见回复", EnterOn: []EventType{EventRunSucceeded},
		ExitOn:        "该 Agent 后续新执行或切换话题",
		ReducedMotion: "关闭跳跃，保留完成角标 + 文字",
	},
	{
		ID: "gent.silent", Purpose: "暂无补充：静态表情，不制造动作",
		Keyframes:  "",
		DurationMS: 0, Easing: EasingEaseInOut, Iteration: "none",
		Trigger: "run.no_reply（单个 Agent 暂无补充）", EnterOn: []EventType{EventRunNoReply},
		AlsoUsedBy:    []string{"round_silence"},
		ExitOn:        "后续轮次产生新执行或新消息",
		ReducedMotion: "本来就是静态，保留\"暂无补充\"文字",
	},
	{
		ID: "gent.waiting", Purpose: "等待中：轻微摇摆",
		Keyframes:  "sway",
		DurationMS: 3400, Easing: EasingEaseInOut, Iteration: "infinite",
		Trigger: "run.queued / run.waiting / run.leased", EnterOn: []EventType{EventRunQueued, EventRunWaiting, EventRunLeased},
		ExitOn:        "进入 running 或执行终态",
		ReducedMotion: "关闭摇摆，保留等待角标 + 原因文案（排队/离线/未登录）",
	},
	{
		ID: "gent.error", Purpose: "异常：抖动 + 汗滴；一块石片错位",
		Keyframes:  "shake + sweat",
		DurationMS: 2800, Easing: EasingEaseInOut, Iteration: "infinite",
		Trigger: "run.failed / run.result_unknown", EnterOn: []EventType{EventRunFailed, EventRunResultUnknown},
		ExitOn:        "出现重试或新轮执行事件",
		ReducedMotion: "关闭抖动与汗滴，保留异常角标 + 可操作原因",
	},
	{
		ID: "loader.assemble", Purpose: "拼合加载：四片依次归位，中央表情与天线最后亮起",
		Keyframes:  "asm0..asm3 + face-pop + ant-pop",
		DurationMS: 2200, DelaysMS: []int{0, 0, 0, 0}, Easing: EasingTokenBase, Iteration: "infinite",
		Sequence:      "石片按关键帧 0/6/12/18% 依次入场，表情在 34%→46% 弹出，天线在 40%→50% 出现；全部在 78%→100% 退出，形成完整循环",
		Trigger:       "等待真实结果的加载占位（提交、构建、发布阶段、接入等待）",
		ExitOn:        "真实结果事件到达即移除；不得设为固定最小时长",
		ReducedMotion: "改为静态石片 + 行内文字进度，不循环",
	},
	{
		ID: "spinner.mosaic", Purpose: "行内拼片转圈（按钮/行内加载）",
		Keyframes:  "ms",
		DurationMS: 1000, DelaysMS: []int{0, 250, 500, 750}, Easing: EasingEaseInOut, Iteration: "infinite",
		Trigger: "行内请求进行中", ExitOn: "请求完成或失败",
		ReducedMotion: "改为静态三点 + 文字",
	},
	{
		ID: "message.append", Purpose: "消息追加：上浮淡入，逐条 50ms 交错",
		Keyframes:  "rise",
		DurationMS: 300, DelaysMS: []int{0, 50, 100, 150, 200, 250}, Easing: EasingTokenBase, Iteration: "once",
		Trigger: "message.created 事件落地，或重连补历史后新增",
		EnterOn: []EventType{EventMessageCreated}, ExitOn: "动画结束即静止；重渲染和重连不得重播",
		ReducedMotion: "仅淡入或直接显示",
	},
	{
		ID: "overlay.modal", Purpose: "弹窗：遮罩淡入 + 面板回弹",
		Keyframes:  "fade + pop",
		DurationMS: 300, Easing: EasingTokenSpring, Iteration: "once",
		Trigger: "用户打开弹窗", ExitOn: "关闭即移除，不做退出动画阻塞操作",
		ReducedMotion: "直接显示/隐藏",
	},
	{
		ID: "drawer.sheet", Purpose: "窄屏详情抽屉：遮罩淡入 + 底部上浮",
		Keyframes:  "fade + rise",
		DurationMS: 350, DelaysMS: []int{0, 0}, Easing: EasingTokenBase, Iteration: "once",
		Trigger: "窄屏打开会话详情", ExitOn: "关闭即移除",
		ReducedMotion: "直接显示/隐藏",
	},
	{
		ID: "toast.enter", Purpose: "操作反馈提示条",
		Keyframes:  "pop",
		DurationMS: 350, Easing: EasingTokenSpring, Iteration: "once",
		Trigger: "真实操作结果（成功/失败/入队）", ExitOn: "自动消失或用户关闭；失败提示保留输入",
		ReducedMotion: "直接显示",
	},
	{
		ID: "progress.grow", Purpose: "进度条按真实阶段生长",
		Keyframes:  "grow-w",
		DurationMS: 900, Easing: EasingTokenBase, Iteration: "once",
		Trigger:       "release.stage_changed / release.target_changed 等真实进度事件",
		EnterOn:       []EventType{EventReleaseStageChanged, EventReleaseTargetChanged},
		ExitOn:        "到达真实阶段值即停止；进度值不得由计时器推进",
		ReducedMotion: "直接跳到当前真实进度",
	},
}

// AnimationSpecs returns all frozen animation parameters.
func AnimationSpecs() []AnimationSpec {
	out := make([]AnimationSpec, len(animationSpecs))
	copy(out, animationSpecs)
	return out
}

// AnimationSpecFor looks up an animation's parameters by ID.
func AnimationSpecFor(id string) (AnimationSpec, bool) {
	for _, spec := range animationSpecs {
		if spec.ID == id {
			return spec, true
		}
	}
	return AnimationSpec{}, false
}

// ReducedMotionPolicy is the contract for reduced-motion mode: every enabling source must take effect.
type ReducedMotionPolicy struct {
	Sources []string `json:"sources"`
	// Stops lists what must stop; Keeps lists the identifying information that must remain.
	Stops []string `json:"stops"`
	Keeps []string `json:"keeps"`
	Note  string   `json:"note"`
}

// ReducedMotion returns the reduced-motion policy.
func ReducedMotion() ReducedMotionPolicy {
	return ReducedMotionPolicy{
		Sources: []string{
			"系统 prefers-reduced-motion: reduce",
			"产品设置\"减少动态效果\"（对应原型 .reduce-motion）",
		},
		Stops: []string{
			"所有循环动效（思考脉冲、处理波动、跳跃、摇摆、抖动、拼合加载、行内转圈）",
			"过渡动画（transition）",
		},
		Keeps: []string{
			"Agent 状态文字标签（思考中/处理中/说完了/暂无补充/等待中/异常/待命）",
			"状态角标图标与语义色",
			"真实进度数值、阶段名称与失败原因",
			"静态表情，不允许用动态表示\"正在思考\"而不给文字",
		},
		Note: "减少动态效果只改变呈现方式，不改变状态机、事件顺序或真实进度；重连与快速连续事件下不得闪回旧状态。",
	}
}
