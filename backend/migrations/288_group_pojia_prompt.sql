-- 分组级内置提示词（无风工作台）。
-- 开启后网关在转发 OpenAI/Codex 与国产 OpenAI 兼容上游时，
-- 把该文本前置注入 instructions / system；文本在分组生命周期内保持不变，
-- 以保持上游 prompt 前缀缓存命中。
ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS pojia_prompt_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS pojia_prompt TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN groups.pojia_prompt_enabled IS
    '是否对该分组请求注入内置提示词';
COMMENT ON COLUMN groups.pojia_prompt IS
    '分组内置提示词正文；为空或未启用时不注入';
