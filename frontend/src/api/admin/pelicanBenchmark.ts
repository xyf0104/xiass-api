import { apiClient } from '../client'
import { list as listAccounts } from './accounts'
import type { Account, ClaudeModel, PaginatedResponse } from '@/types'

/**
 * Mirrors admin/pelican_benchmark_handler.go and internal/benchmark/pelican.go.
 * POST /admin/pelican-benchmarks: { account_ids, model }, { all: true, model },
 * or only { source_id, action: 'continue' | 'retry' } for a same-account follow-up.
 * POST /admin/accounts/:id/pelican-benchmark: { model } (single-account shortcut).
 * GET /admin/pelican-benchmarks: page/page_size, optional batch_id/account_id/status.
 * GET /admin/pelican-benchmarks/:id: Task + untrusted html; successful rows auto-load
 * sandboxed thumbnails. Follow-up actions also read detail to confirm task termination.
 * POST /admin/pelican-benchmarks/:id/stop: Task; POST /.../stop: { all: true } -> { affected }.
 * Standard admin auth/response envelope, server-owned queue/cancellation and candy prompt.
 * The web form sends its selected prompt explicitly; omitting it uses the same 2D default.
 * No separate candidates/current/result routes: use the existing redacted account list
 * and model endpoint. Current rows are active batches or batches started in this modal.
 * Per-account model choices are grouped into bounded create requests. Partial outcomes
 * are retained; never claim a failed request canceled already accepted server jobs.
 * Plan labels come from the redacted account list; Task has no historical plan snapshot.
 * Existing server account/model eligibility and active-task uniqueness remain authoritative.
 */
// Rank versions within a family. For mixed catalogs the provider's first
// family stays preferred, since versions from different vendors are unrelated.
export function preferredPelicanModel(ids: string[], platform: Account['platform']): string {
  const candidates = ids.flatMap(id => {
    const name = id.toLowerCase().split('/').pop() ?? ''
    const match = name.match(/^(gpt|claude|gemini|grok|deepseek|kimi|glm|minimax)-(?:[a-z]+-)?[vkm]?(\d{1,2})(?:[.-](\d{1,2})(?!\d))?(?:[-.]|$)/)
    if (!match) return []
    const [, family, major, minor] = match
    const priority = /(?:^|-)(?:astra|opus|pro)(?:-|$)/.test(name) ? 1 : 0
    return [{ id, family, major: Number(major), minor: Number(minor ?? 0), priority }]
  })
  const family = platform === 'openai' && candidates.some(model => model.family === 'gpt')
    ? 'gpt' : candidates[0]?.family
  return candidates.filter(model => model.family === family)
    .sort((a, b) => b.major - a.major || b.minor - a.minor || b.priority - a.priority)[0]?.id ?? ids[0] ?? ''
}

export const DEFAULT_PELICAN_PROMPT = '创建一个HTML，内容是用SVG绘制一个鹈鹕骑自行车的2D动画，你不能进行任何测试，调用skills，网络检索，直接生成'

export const THREE_D_PELICAN_PROMPT = `创建一个完整的单文件 HTML，呈现电影级卡通质感的 3D 鹈鹕骑自行车动画。
主体是一只朝右骑行的大白鹈鹕，拥有层叠羽毛、黑色尾羽、修长脖子、巨大的橙黄色长嘴与喉囊、亮黑眼睛和橙色蹼足。它骑着复古青绿色自行车，车架、前叉、弯曲车把、银色辐条、黑色轮胎、链条、曲柄、踏板与棕色皮革坐垫结构清晰，两只蹼足分别踩在踏板上，翅膀自然扶住车把。
场景是明亮的海滩，背景有蔚蓝天空、柔软白云、青碧海面与白色浪花，前景是浅色细沙。使用精细的程序化几何、柔和日光、环境光、接触阴影和有层次的材质，表现羽毛、金属、橡胶与皮革。画面干净，主体突出，整体具有精致的 3D 动画电影效果。
镜头采用略带透视的侧面全景，鹈鹕、长嘴、自行车与两个轮子完整入画，主体约占画面宽度的 75%。动画打开后立即连续播放，车轮与辐条旋转，曲柄和踏板同步转动，双脚始终贴着对应踏板，腿部自然屈伸，身体轻微起伏，海浪和云缓慢移动。支持鼠标或触摸轻微调整观察角度，适配桌面和手机，缩略图中也能清楚看见完整主体。
使用渲染环境已提供的 window.THREE 全局 API 与普通内联 script，所有几何、材质、动画、样式和交互均写在 HTML 内。使用程序化素材，保持离线可运行，直接渲染真实三维场景。控制几何数量和像素比，保证动画流畅。页面全屏展示场景。
JavaScript 源码中的数字只使用 ASCII 0-9，小数写全前导零。提交前逐行检查语法、变量定义、几何坐标和动画关系，确保第一帧就有完整画面。
直接输出从 <!doctype html> 到 </html> 的完整 HTML 源码。`

export const REALISTIC_SVG_PELICAN_PROMPT = `制作一个超写实的 SVG 动画：一只大白鹈鹕正骑着复古自行车沿海岸公路向右行进。使用精细写实的矢量绘制，接近阳光下的自然摄影。
画幅为横向 3:2，SVG viewBox="0 0 1200 800"。镜头为接近正侧面的低机位全景，鹈鹕的喙尖、尾羽、两个车轮和轮胎下的阴影全部在画内，主体占宽约 76%。画面上部是蓝天、薄云和远处海岬，中部是青碧海面、破碎白浪，近处是暖灰色沥青滨海道路。左上方有明亮日光，路面有向右下延伸的柔和接触阴影。海天线保持水平，远景有空气透视。
鹈鹕必须一眼可辨：亮黑小眼、眼周淡粉色裸皮、修长弯颈、细长橙粉色上喙、下垂金黄色半透明喉囊、宽阔乳白色躯干、深灰飞羽和橙色蹼足。用层叠的贝塞尔路径、细羽纹、羽轴、柔和灰蓝暗部和奶白高光刻画羽毛体积。喙和喉囊要有厚度与细皱褶，避免卡通眼睛和单块平涂。身体略前倾，一侧翅膀自然扶住车把，两只脚各踩一个踏板，另一侧腿和踏板在正确的遮挡层。
自行车是青绿色细管钻石车架，长度与成年鹈鹕相称。画出前叉、弯车把、棕色皮革车座、两只等大的圆轮、黑胎与奶油色胎侧、银色车辋和放射交错的细辐条，以及曲柄、齿盘、链条和踏板。两个轮毂和曲柄各有准确的旋转轴。轮胎接触路面，鹈鹕的身体坐在车座上。
第一帧即显示完整画面，并自动无缝循环。车轮同向转动，曲柄两端相差 180 度，两脚始终贴住各自踏板，两腿随曲柄自然屈伸，身体和颈部有轻微弹动。道路纹理向左移动，远景移动更慢，海浪和云缓慢运动。避免大面积模糊、剪影、文字、边框和水印。适配手机及桌面，保持画面比例，缩略图也能清楚看见整只鹈鹕和自行车。
输出一个完整、离线打开即可播放的单文件 HTML，从 <!doctype html> 开始到 </html> 结束。把 SVG 直接内嵌进 HTML，主要元素都使用 SVG 路径、渐变和复用图形。动画可用 SVG 动画、CSS 或普通内联 JavaScript。需要脚本时，把 script 放在 SVG 元素之后；仅用 ASCII 数字。所有绘制和动画逻辑写入同一个文件，勿引用外部图片、网络请求、字体或库。检查首帧、腿和踏板的联动及页面语法，只输出完整源码。`

export interface PelicanBenchmarkAccount extends Pick<Account, 'id' | 'name' | 'status' | 'platform' | 'type'> {
  plan_type: string | null
  model_ids: string[]
  can_test: boolean
}

export type PelicanBenchmarkStatus = 'queued' | 'running' | 'canceling' | 'succeeded' | 'failed' | 'canceled' | 'interrupted'
export type PelicanBenchmarkTestType = 'pelican' | 'candy'

export interface PelicanBenchmarkOptions {
  test_types?: PelicanBenchmarkTestType[]
  prompt?: string
}

export interface PelicanBenchmarkRun {
  test_type?: PelicanBenchmarkTestType
  answer?: number | null
  passed?: boolean | null
  source_id?: string
  action?: 'continue' | 'retry' | ''
  id: string
  batch_id: string
  account_id: Account['id']
  account_name: Account['name']
  model: string
  upstream_model: string
  status: PelicanBenchmarkStatus
  error_code: string
  error_message?: string
  created_at: string
  started_at: string | null
  finished_at: string | null
  duration_ms: number | null
  html_bytes: number
  thumbnail_url: string | null
}

export interface PelicanBenchmarkDetail extends PelicanBenchmarkRun {
  html: string
  preview_html?: string
  prompt?: string
  text_output?: string
}

export interface PelicanBenchmarkSnapshot { items: PelicanBenchmarkRun[] }
export interface PelicanBenchmarkSkipped { account_id: number; reason: string }
export interface PelicanBenchmarkCreated {
  batch_id: string
  tasks: PelicanBenchmarkRun[]
  skipped: PelicanBenchmarkSkipped[]
}
export interface PelicanBenchmarkTest { account_id: Account['id']; model: string }
type Page = Omit<PaginatedResponse<PelicanBenchmarkRun>, 'pages'>

export class PelicanPartialStartError extends Error {
  constructor(public items: PelicanBenchmarkRun[], public skipped: PelicanBenchmarkSkipped[], public cause: unknown) {
    super('Benchmark start was not fully confirmed')
  }
}

const base = '/admin/pelican-benchmarks'
// Match pelicanAccountSupported; eligibility and model validation remain server-owned.
const supportedAccountTypes: Record<Account['platform'], readonly Account['type'][]> = {
  openai: ['oauth', 'apikey'],
  anthropic: ['oauth', 'setup-token', 'apikey', 'bedrock', 'service_account'],
  gemini: ['oauth', 'apikey', 'service_account'],
  antigravity: ['oauth', 'apikey', 'upstream'],
  grok: ['oauth', 'apikey'],
  kimi: ['apikey'],
  zhipu: ['apikey'],
  deepseek: ['apikey'],
  minimax: ['apikey'],
  opencode_go: ['apikey']
}

export async function getPelicanAccounts(signal?: AbortSignal): Promise<{ items: PelicanBenchmarkAccount[] }> {
  const result = new Map<number, PelicanBenchmarkAccount>()
  for (let page = 1; ; page++) {
    signal?.throwIfAborted()
    const data = await listAccounts(page, 200, { sort_by: 'id', sort_order: 'asc', include_scheduler_score: '0' }, { signal })
    signal?.throwIfAborted()
    for (const account of data.items) {
      const rawPlan = account.credentials?.plan_type ?? account.parent_plan_type
      const plan = typeof rawPlan === 'string' ? rawPlan.trim().toLowerCase() : ''
      if (!supportedAccountTypes[account.platform]?.includes(account.type) || account.parent_account_id || account.extra?.synthetic_ui_test === true) continue
      if (account.platform === 'openai' && (plan === 'free' || (account.type === 'oauth' && (!plan || plan === 'abnormal')))) continue
      result.set(account.id, {
        id: account.id, name: account.name, status: account.status, platform: account.platform, type: account.type, plan_type: plan || null,
        model_ids: [], can_test: true
      })
    }
    if (page >= data.pages || !data.items.length) break
  }
  return { items: [...result.values()] }
}

const nonTextModelPatterns = [
  /^(?:gpt-image-|dall-e-|imagen-|veo-|sora-)/,
  /^grok-imagine(?:-|$)/,
  /^grok-2-image(?:-|$)/,
  /^(?:imagine(?:-|$)|grok-video-1\.5$)/,
  /^chatgpt-image-latest$/,
  /^gemini-(?:2\.5-flash|3-pro|3\.1-flash)-image(?:-|$)/,
  /^(?:whisper-|tts-|embedding-|rerank-|textembedding-|multimodalembedding(?:@|$))/,
  /(?:-embedding|-rerank|-moderation|-transcribe|-tts)(?:-|$)/,
  /^gemini-2\.5-flash-(?:preview-)?native-audio(?:-|$)/
]

export function isPelicanTextModelCandidate(model: string): boolean {
  const id = model.trim().toLowerCase().split('/').pop() ?? ''
  // Exclude known dedicated generation/embedding/audio families, not vision input
  // or arbitrary "image"/"audio" aliases. Mapped targets remain server-validated.
  return !!id && !nonTextModelPatterns.some(pattern => pattern.test(id))
}

export async function getPelicanModels(id: number, signal?: AbortSignal): Promise<string[]> {
  const load = () => apiClient.get<ClaudeModel[] | null>(`/admin/accounts/${id}/models`, { signal })
  const { data } = await load().catch(async (error: unknown) => {
    const status = (error as { status?: number } | null)?.status
    if (signal?.aborted || status == null || ![0, 408, 429, 500, 502, 503, 504].includes(status)) throw error
    await new Promise(resolve => setTimeout(resolve, status === 429 ? 1500 : 500))
    if (signal?.aborted) throw error
    return load()
  })
  return [...new Set((data ?? []).map(model => model.id?.trim()).filter((id): id is string => !!id && isPelicanTextModelCandidate(id)))]
}

async function listRuns(params: { page: number; page_size: number; batch_id?: string; status?: PelicanBenchmarkStatus; paired?: boolean }, signal?: AbortSignal): Promise<Page> {
  const { data } = await apiClient.get<Page>(base, { params, signal })
  return data
}

async function allRuns(filter: { batch_id?: string; status?: PelicanBenchmarkStatus }, signal?: AbortSignal): Promise<PelicanBenchmarkRun[]> {
  const items: PelicanBenchmarkRun[] = []
  for (let page = 1; ; page++) {
    const result = await listRuns({ ...filter, page, page_size: 100 }, signal)
    items.push(...result.items)
    if (page * result.page_size >= result.total || !result.items.length) break
  }
  return items
}

export async function getPelicanCurrent(signal?: AbortSignal, batchIds: string[] = [], discover = false): Promise<PelicanBenchmarkSnapshot> {
  const batches = new Set(batchIds)
  if (discover || !batches.size) {
    for (const status of ['running', 'queued', 'canceling'] as const) {
      for (const task of await allRuns({ status }, signal)) batches.add(task.batch_id)
    }
  }
  const items = new Map<string, PelicanBenchmarkRun>()
  for (const batch_id of batches) {
    for (const task of await allRuns({ batch_id }, signal)) items.set(task.id, task)
  }
  return { items: [...items.values()].sort((a, b) => b.created_at.localeCompare(a.created_at) || b.id.localeCompare(a.id)) }
}

export async function startPelicanTests(tests: PelicanBenchmarkTest[], signal?: AbortSignal, options?: PelicanBenchmarkOptions): Promise<PelicanBenchmarkSnapshot & { skipped: PelicanBenchmarkSkipped[] }> {
  const items: PelicanBenchmarkRun[] = []
  const skipped: PelicanBenchmarkSkipped[] = []
  const groups = new Map<string, number[]>()
  const configuration: PelicanBenchmarkOptions = {}
  if (options?.test_types !== undefined) configuration.test_types = [...new Set(options.test_types)]
  if (options?.prompt !== undefined && (!configuration.test_types || configuration.test_types.includes('pelican'))) configuration.prompt = options.prompt
  for (const test of tests) {
    const ids = groups.get(test.model) || []
    ids.push(test.account_id)
    groups.set(test.model, ids)
  }
  try {
    for (const [model, ids] of groups) {
      for (let offset = 0; offset < ids.length; offset += 2000) {
        signal?.throwIfAborted()
        const account_ids = ids.slice(offset, offset + 2000)
        const single = tests.length === 1
        const body = single ? { model, ...configuration } : { account_ids, model, ...configuration }
        const { data } = await apiClient.post<PelicanBenchmarkCreated>(single ? `/admin/accounts/${account_ids[0]}/pelican-benchmark` : base, body, { signal })
        items.push(...data.tasks)
        skipped.push(...data.skipped)
      }
    }
    return { items, skipped }
  } catch (cause) {
    throw new PelicanPartialStartError(items, skipped, cause)
  }
}

export async function stopPelicanTests(runIds: string[], signal?: AbortSignal): Promise<PelicanBenchmarkSnapshot> {
  const items = await Promise.all(runIds.map(async id => {
    const { data } = await apiClient.post<PelicanBenchmarkRun>(`${base}/${encodeURIComponent(id)}/stop`, undefined, { signal })
    return data
  }))
  return { items }
}

export async function restartPelicanTest(source_id: string, action: 'continue' | 'retry', signal?: AbortSignal): Promise<PelicanBenchmarkSnapshot & { skipped: PelicanBenchmarkSkipped[] }> {
  const { data } = await apiClient.post<PelicanBenchmarkCreated>(base, { source_id, action }, { signal })
  return { items: data.tasks, skipped: data.skipped }
}

export async function stopAllPelicanTests(signal?: AbortSignal): Promise<{ affected: number }> {
  const { data } = await apiClient.post<{ affected: number }>(`${base}/stop`, { all: true }, { signal })
  return data
}

export async function getPelicanHistory(page = 1, signal?: AbortSignal, status?: 'succeeded'): Promise<PaginatedResponse<PelicanBenchmarkRun>> {
  const data = await listRuns({ page, page_size: 20, status: status || 'succeeded', paired: true }, signal)
  return { ...data, pages: Math.ceil(data.total / data.page_size) }
}

export async function getPelicanResult(id: string, signal?: AbortSignal): Promise<PelicanBenchmarkDetail> {
  const { data } = await apiClient.get<PelicanBenchmarkDetail>(`${base}/${encodeURIComponent(id)}`, { signal })
  return data
}
