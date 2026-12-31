# Bot 人设写入 sys_prompt 设计

日期：2026-12-30

## 目标

对齐 Grok Bot 的创建体验：新建 Bot 时只起名，不预填人设。主人在 Bot Client 里交代职责后，把人设写入 Managed Agent 的 `sys_prompt`。Bot Client 和钉钉群共用这一份人设。

## 已确认约束

- 人设是 Bot 级。同一个 Bot 对所有使用者、Bot Client 和钉钉群使用同一套人设。
- 人设主要在 Bot Client 里对该 Bot 交代和修改。钉钉群只按这套人设回答。
- 只有 Bot 主人，以及 `admin` / `bot_admin`，可以定人设、改人设。
- 空人设时，主人第一次打开对话，Bot 先问职责、资料来源和边界，确认后再记住。
- 权威存储是 Managed Agent 的 `sys_prompt`，不把主职责放进用户记忆或 Bot 记忆。

## 现状

- 侧栏创建和对话式 `create_bot` 默认写出空 `system`。
- 数据面每轮从 Agent 版本快照读取 `system`，作为 AgentScope `ReActAgent` 的基础 system prompt。
- 控制面已有 `PATCH /api/v1/agents/{id}/definition`，更新后会生成新版本。
- 数据面按快照指纹缓存会话 Agent。快照变化后，下一轮会重建。
- 钉钉通道把群消息送进该 Bot 的 Managed Session，不单独保存人设。
- 用户记忆、沟通规则、Bot 记忆继续只做补充，不承担主职责。

## 主流程

1. 创建 Bot 时继续只提交名字，`sys_prompt` 保持为空。
2. 主人或管理员在 Bot Client 打开该 Bot，且 `sys_prompt` 为空时，进入人设采集。
3. Bot 询问职责、资料来源和边界。信息不够就继续问，不提前落库。
4. Bot 复述整理后的人设，主人明确同意后才写入。
5. 适配层读取当前 definition，只改 `system`，其余字段原样带回，调用现有 definition PATCH，生成新版本。
6. 之后 Bot Client 和钉钉群都从同一份 Agent 快照读取新人设。

钉钉群不做人设采集。已有空人设 Bot，例如当前的「答疑bot」，下次主人在 Bot Client 打开时走同一套首轮询问。

## 权限

可改人设的人：

- Bot 主人
- `admin`
- `bot_admin`

主人按现有归属链认定，顺序为：

1. `plaza.owner_id`
2. 私有 Bot 元数据里的 `owner_id`
3. 发布者
4. `cp.agent_creator_meta.created_by`

当前「答疑bot」没有私有标记，创建人是 `admin`，因此主人是 `admin`。

拒绝规则：

- 访客在 Bot Client 里可以提问，不能改人设。
- 钉钉群里任何人设修改请求都拒绝，并说明只能由主人在 Bot Client 里改。

## 写入

不新增人设库。写入路径：

1. 读取当前 Agent definition 和 version。
2. 校验操作者、会话归属、新人设非空。
3. 仅替换 `system`，其它 definition 字段保持不变。
4. 调用 `PATCH /api/v1/agents/{id}/definition`。
5. 若版本冲突，重读后再写一次。仍失败则告知主人未保存，旧人设保持不变。

写入成功后，同步把一句职责摘要写进 `description`，只用于列表展示，不作为运行时权威。

主人之后再说「改成先给结论」，走同一条覆盖写入，不写进用户记忆。

## 运行时读取

- Bot Client 会话和钉钉 Managed Session 都通过控制面 resolve 拿到 Agent 快照。
- 数据面把快照里的 `system` 设为 HarnessAgent / ReActAgent 的基础 `sysPrompt`。
- 快照进入会话缓存指纹。人设更新后，下一轮自动使用新版本。
- 钉钉通道不缓存一份独立人设。

## 首轮采集

触发条件必须同时成立：

- 当前入口是 Bot Client 中该 Bot 自己的对话
- 当前用户是主人或管理员
- 该 Bot 的 `sys_prompt` 为空

不触发的情况：

- 访客打开空人设 Bot
- 钉钉群提问
- 人设已经存在

触发后，适配层在本轮用户消息前插入内部引导，不把引导原文展示给用户。Bot 询问：

1. 负责什么
2. 用什么资料
3. 什么不能做

主人可以一次答完，也可以分几轮补充。未确认前的问答只留在当前 Bot Client 会话历史里，不另建草稿表。

## 人设文本

确认后写成固定结构，例如：

```text
你是「答疑bot」。
职责：回答企业内部业务和产品使用问题。
资料：优先使用已接入的企业知识库和当前对话；没有依据时明确说不知道。
边界：不编造制度、数据和来源；不执行未授权的外部操作。
风格：简洁、专业、准确的中文，先给结论，再补充必要说明。
```

保存前必须复述并得到主人明确同意。保存成功后告知：之后 Bot Client 和钉钉群都会按这套人设回答。

人设已存在时，不再反复开场询问。主人直接提出修改，Bot 复述变更，确认后覆盖 `sys_prompt` 并升版本。

## 异常处理

- 主人未确认，不写 `sys_prompt`。
- 访客或钉钉群要求改人设，直接拒绝。
- 写入失败或版本冲突重试仍失败，明确说明未保存，旧人设不变。
- 人设为空时，钉钉群仍可回答，但不声称自己已有固定职责。
- 首轮引导只作为内部指令，不把原文发到聊天里。

## 非目标

- 不改 AgentScope 上游核心 prompt 拼装。
- 不把人设写入用户热记忆、`AGENTS.md` 或 Bot 记忆作为权威源。
- 不在钉钉群采集或修改人设。
- 不在本次把用户级沟通规则改成 Bot 级人设。
- 不自动给历史空人设 Bot 填默认答疑提示词。

## 实现落点

按 fork 二开约束，优先新增文件，原文件只做最小接入：

- Bot Client 适配层：首轮引导、确认后写入、权限校验。
- 数据面：如需内部引导，用新增 middleware 或现有 turn 输入拼装，不改上游 `ReActAgent`。
- 控制面：复用现有 definition 更新，不改默认创建语义。

## 验收

1. 新建 Bot 后，`sys_prompt` 仍为空。
2. 主人在 Bot Client 打开空人设 Bot，会被询问职责、资料和边界。
3. 主人确认后，库里的 `sys_prompt` 更新，Agent 版本加一。
4. 同一 Bot 在 Bot Client 再问，按新人设回答。
5. 钉钉群下一次提问，也按同一套人设回答。
6. 访客和钉钉群成员改人设失败。
7. 主人再次修改并确认后，Bot Client 和钉钉群都切到新人设。
