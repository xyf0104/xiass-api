// Package benchmark owns administrator-initiated, non-billing benchmark jobs.
package benchmark

import (
	"context"
	"errors"
	"regexp"
	"time"
)

const (
	DefaultModel = "gpt-6-astra"
	Prompt       = `创建一个完整的单文件 HTML，呈现电影级卡通质感的 3D 鹈鹕骑自行车动画。
主体是一只朝右骑行的大白鹈鹕，拥有层叠羽毛、黑色尾羽、修长脖子、巨大的橙黄色长嘴与喉囊、亮黑眼睛和橙色蹼足。它骑着复古青绿色自行车，车架、前叉、弯曲车把、银色辐条、黑色轮胎、链条、曲柄、踏板与棕色皮革坐垫结构清晰，两只蹼足分别踩在踏板上，翅膀自然扶住车把。
场景是明亮的海滩，背景有蔚蓝天空、柔软白云、青碧海面与白色浪花，前景是浅色细沙。使用精细的程序化几何、柔和日光、环境光、接触阴影和有层次的材质，表现羽毛、金属、橡胶与皮革。画面干净，主体突出，整体具有精致的 3D 动画电影效果。
镜头采用略带透视的侧面全景，鹈鹕、长嘴、自行车与两个轮子完整入画，主体约占画面宽度的 75%。动画打开后立即连续播放，车轮与辐条旋转，曲柄和踏板同步转动，双脚始终贴着对应踏板，腿部自然屈伸，身体轻微起伏，海浪和云缓慢移动。支持鼠标或触摸轻微调整观察角度，适配桌面和手机，缩略图中也能清楚看见完整主体。
使用渲染环境已提供的 window.THREE 全局 API 与普通内联 script，所有几何、材质、动画、样式和交互均写在 HTML 内。使用程序化素材，保持离线可运行，直接渲染真实三维场景。控制几何数量和像素比，保证动画流畅。页面全屏展示场景。
JavaScript 源码中的数字只使用 ASCII 0-9，小数写全前导零。提交前逐行检查语法、变量定义、几何坐标和动画关系，确保第一帧就有完整画面。
直接输出从 <!doctype html> 到 </html> 的完整 HTML 源码。`
	MaxHTMLBytes = 1 << 20
	MaxBatchSize = 2000
	RunTimeout   = 10 * time.Minute
)

var (
	ErrNotFound  = errors.New("benchmark not found")
	ErrBusy      = errors.New("account already has an active benchmark of this type")
	ErrTooLarge  = errors.New("benchmark HTML exceeds 1 MiB")
	ErrStopped   = errors.New("benchmark no longer running")
	modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,199}$`)
)

func ValidModel(model string) bool { return modelPattern.MatchString(model) }

func ValidStatus(status string) bool {
	switch status {
	case "queued", "running", "canceling", "succeeded", "failed", "canceled", "interrupted":
		return true
	}
	return false
}

// Task cannot serialize prompts or generated output. Detail DTOs expose that text.
type Task struct {
	ID              string     `json:"id"`
	BatchID         string     `json:"batch_id"`
	AccountID       int64      `json:"account_id"`
	AccountName     string     `json:"account_name"`
	Model           string     `json:"model"`
	TestType        string     `json:"test_type"`
	Answer          *int       `json:"answer"`
	Passed          *bool      `json:"passed"`
	Prompt          string     `json:"-"`
	ExecutionNodeID string     `json:"execution_node_id"`
	SourceID        string     `json:"source_id"`
	Action          string     `json:"action"`
	UpstreamModel   string     `json:"upstream_model"`
	Status          string     `json:"status"`
	ErrorCode       string     `json:"error_code"`
	ErrorMessage    string     `json:"error_message"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	DurationMS      *int64     `json:"duration_ms"`
	HTMLBytes       int        `json:"html_bytes"`
	ThumbnailURL    *string    `json:"thumbnail_url"`
}

type Detail struct {
	Task
	HTML       string `json:"html"`
	TextOutput string `json:"text_output"`
}

type Filter struct {
	AccountID int64
	BatchID   string
	Status    string
	Page      int
	PageSize  int
	Paired    bool
}

type Page struct {
	Items    []Task `json:"items"`
	Total    int64  `json:"total"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

type Skipped struct {
	AccountID int64  `json:"account_id"`
	Reason    string `json:"reason"`
}

type Created struct {
	BatchID string    `json:"batch_id"`
	Tasks   []Task    `json:"tasks"`
	Skipped []Skipped `json:"skipped"`
}

// Store transitions and its active account/test-type index are the authority,
// including when the admin request and the runner use different processes.
type Store interface {
	Create(context.Context, []Task) ([]Task, []Skipped, error)
	Claim(context.Context, string) (*Task, error)
	Get(context.Context, string) (*Task, error)
	Detail(context.Context, string) (*Detail, error)
	List(context.Context, Filter) (*Page, error)
	SetUpstreamModel(context.Context, string, string, string) error
	Finish(context.Context, string, string, string, Output) error
	Stop(context.Context, string, int64) (int64, error)
}

type Output struct {
	HTML         string
	TextOutput   string
	ErrorCode    string
	ErrorMessage string
}

type Runner interface {
	RunPelicanBenchmark(context.Context, int64, string, func(string) error) (Output, error)
}

type continuationKey struct{}

// Continuation carries only bounded model output, never credentials or customer history.
func WithContinuation(ctx context.Context, text string) context.Context {
	return context.WithValue(ctx, continuationKey{}, text)
}

func Continuation(ctx context.Context) (string, bool) {
	text, ok := ctx.Value(continuationKey{}).(string)
	return text, ok
}
