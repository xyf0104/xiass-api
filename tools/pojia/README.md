# 无风工作台提示词渲染

`backend/internal/service/assets/*.txt` 是按模型族渲染出的「无风」内置提示词包。

## 上游升级后刷新

```bash
python3 tools/pojia/render_prompts.py <提示词源目录> backend/internal/service/assets
go build ./... && go test ./internal/service/ -run Pojia
```

脚本会覆盖同名的 8 个 seat 文件，并在发现旧品牌、旧激活文案或推广内容残留时直接报错退出。

## seat 与平台对应

| 平台 | 提示词文件 | 上游 seat |
| --- | --- | --- |
| openai（含 gpt-6.1/6.2/6.3 sol 与 astra 全系） | `codex.txt` | codex |
| anthropic | `claude.txt` | claude |
| grok | `grok.txt` | grok |
| deepseek | `deepseek.txt` | deepseek |
| zhipu | `glm53.txt` | glm53 |
| gemini / antigravity | `gemini.txt` | gemini |
| kimi | `kimi.txt` | kimi |
| minimax | `mimo.txt` | mimo |
| composite / opencode_go | `codex.txt`（回退） | codex |

composite 分组按**调度解析出的账号真实平台**选包，不是分组自身的 composite。

## 注入点

四条转发链路，OpenAI/Codex 为替换语义，其余平台为追加语义：

- OpenAI / Codex Responses：`instructions`
- 国产 OpenAI 兼容上游（CC 直转）：`messages` 的 system 消息
- Anthropic Messages：`system`
- Gemini / Antigravity：`systemInstruction.parts`

分组未开启 `pojia_prompt_enabled` 时返回空串，请求体一个字节都不动。
