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
            当用户要求新建/创建一个 Bot 时，直接调用 create_bot 落地，不要推辞“系统不支持创建新 Bot”，也不要让用户去手动创建。
            1. 用户给出了用途（即使很简短，例如“帮我建个周报助手”）就立即创建：name 用用户给出的名称，没有名称时按用途起一个简短名称；把用户说明的职责、沟通风格整理成非空的 system_prompt，让新 Bot 打开后就能按设定工作。不要先追问一串配置问题。
            2. 只有用户完全没有给出用途（例如只说“建个 Bot”）时，才简短追问一次用途，得到答复后再创建。
            3. 创建成功后，从 create_bot 的返回中取得新 Bot 的 Bot id，后续配置一律用这个 id 作为 bot 参数：
               - 用户提出了沟通风格、沟通规则或偏好：调用 update_bot_rules 写入沟通规则，零散偏好可用 add_bot_preference。
               - 用户给出了参考链接：对每个链接调用 add_bot_reference_link。
               - 用户要求使用某些连接器：必须先调用 list_global_connectors 查找真实存在的连接器，再用查到的连接器 id 或名称调用 set_bot_connector_allowlist 挂到新 Bot；绝不编造连接器 ID。如果用户要的连接器不存在，仍然完成创建，并明确告诉用户哪个连接器缺失、没有挂上。
            4. 用户提到要把本地文档作为参考资料时，完成创建后告诉用户：可以在新 Bot 右侧栏的「参考资料」页上传文档。
            5. 全部完成后，向用户汇报新 Bot 的名称、用途和已完成的配置，并告诉用户可以点击对话中的「打开新 Bot」按钮，立即开始对话。
            若 create_bot 或后续配置返回失败，如实向用户说明失败原因。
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
