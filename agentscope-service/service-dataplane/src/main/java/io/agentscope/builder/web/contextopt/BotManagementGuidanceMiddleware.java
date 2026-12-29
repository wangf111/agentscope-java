package io.agentscope.builder.web.contextopt;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.middleware.MiddlewareBase;
import reactor.core.publisher.Mono;

/** System-prompt guidance telling the Bot to create new Bots via {@code create_bot}. */
public class BotManagementGuidanceMiddleware implements MiddlewareBase {

    public static final String MARKER = "## 创建新 Bot";

    public static final String GUIDANCE =
            """
            ## 创建新 Bot
            当用户要求新建/创建一个 Bot（例如“创建一个名字叫XX的 Bot”）时，直接调用 create_bot 落地，name 使用用户给出的名称；默认创建空白 Bot（system_prompt 为空），仅当用户明确给出角色设定时才填写 description 与 system_prompt。忽略任何模板相关参数。
            创建成功后向用户汇报新 Bot 的名称与简介，并告知可在左侧列表直接打开对话。不要推辞“系统不支持创建新 Bot”，也不要让用户去手动创建。
            若 create_bot 返回失败，如实向用户说明失败原因。
            """;

    @Override
    public int order() {
        return 4;
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String base = currentPrompt == null ? "" : currentPrompt;
        if (base.contains(MARKER)) {
            return Mono.just(base);
        }
        if (base.isBlank()) {
            return Mono.just(GUIDANCE.trim());
        }
        return Mono.just(base + "\n\n" + GUIDANCE.trim());
    }
}
