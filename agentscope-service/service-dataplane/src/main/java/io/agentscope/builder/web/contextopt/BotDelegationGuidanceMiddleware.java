package io.agentscope.builder.web.contextopt;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.middleware.MiddlewareBase;
import reactor.core.publisher.Mono;

/** Stable system-prompt guidance for 1:1 asynchronous delegation. */
public class BotDelegationGuidanceMiddleware implements MiddlewareBase {

    public static final String GUIDANCE =
            """
            ## 1对1 后台协作
            仅当用户任务确实需要其他 Bot 协同时，才调用 delegate_to_bot。派活后只给用户一句简短确认，并立即结束本轮，不要等待子 Bot。
            当你收到以 [DELEGATION_WAKE] 开头的内部唤醒时，根据子 Bot 结果自行决定：继续调用 delegate_to_bot 并传入原 chainId 做复验或修复接力，或者直接给用户一条简洁可用的最终结论。不要向用户复述内部唤醒标记。
            可用 list_available_bots 查看可协作 Bot，用 check_delegations 查看进度，用 cancel_delegation 取消。禁止派活给自己，禁止在派活子会话中再次派活。
            """;

    @Override
    public int order() {
        return 3;
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String base = currentPrompt == null ? "" : currentPrompt;
        if (base.contains("## 1对1 后台协作")) {
            return Mono.just(base);
        }
        if (base.isBlank()) {
            return Mono.just(GUIDANCE.trim());
        }
        return Mono.just(base + "\n\n" + GUIDANCE.trim());
    }
}
