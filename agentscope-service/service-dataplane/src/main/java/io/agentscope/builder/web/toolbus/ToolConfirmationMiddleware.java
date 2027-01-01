/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.builder.web.toolbus;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.RuntimeConnectorSupport;
import io.agentscope.builder.web.catalog.spec.AgentSpecCodec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes;
import io.agentscope.builder.web.contextopt.MainBotToolMetadata;
import io.agentscope.builder.web.contextopt.ToolApprovalClient;
import io.agentscope.builder.web.managed.AgentVersionSnapshot;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedTurnContext;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.event.ToolResultEndEvent;
import io.agentscope.core.event.ToolResultStartEvent;
import io.agentscope.core.event.ToolResultTextDeltaEvent;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.message.ToolResultState;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.state.AgentState;
import io.agentscope.core.tool.ToolRequestConfig;
import io.agentscope.core.tool.ToolResultMessageBuilder;
import io.agentscope.core.tool.Toolkit;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Function;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.context.annotation.Lazy;
import org.springframework.stereotype.Component;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;

/**
 * Harness middleware that enforces per-tool permission policies. Tools configured with
 * {@code always_ask} pause execution until the user confirms via {@link ToolConfirmationCoordinator}.
 */
@Component
public class ToolConfirmationMiddleware implements MiddlewareBase {

    private static final Logger log = LoggerFactory.getLogger(ToolConfirmationMiddleware.class);
    private static final ObjectMapper JSON_MAPPER = new ObjectMapper();

    public static final String POLICY_ALWAYS_ALLOW = "always_allow";
    public static final String POLICY_ALWAYS_ASK = "always_ask";
    public static final String POLICY_DENY = "deny";
    private static final String POLICY_DENY_MESSAGE =
            "Tool execution denied by the agent's configured permission policy.";
    private static final String HUMAN_DENY_MESSAGE =
            "Tool execution was rejected by human approval or the approval timed out.";
    private static final String POLICY_LOAD_DENY_MESSAGE =
            "Tool execution denied because the pinned permission policy could not be loaded.";
    private static final String INVALID_POLICY_DENY_MESSAGE =
            "Tool execution denied because its permission policy is invalid.";
    private static final String UNAVAILABLE_TOOL_MESSAGE_TEMPLATE =
            "Tool '%s' is unavailable because its connector is disabled or the tool is not"
                    + " registered.";

    private final ToolConfirmationCoordinator coordinator;
    private final DataSessionService sessionService;
    private final RuntimeConnectorSupport runtimeConnectorSupport;
    private final ToolApprovalClient toolApprovalClient;
    private final ControlPlaneClient controlPlaneClient;
    private final java.util.concurrent.ConcurrentHashMap<String, Boolean> delegatedSessionCache =
            new java.util.concurrent.ConcurrentHashMap<>();

    public ToolConfirmationMiddleware(
            ToolConfirmationCoordinator coordinator, @Lazy DataSessionService sessionService) {
        this(coordinator, sessionService, null);
    }

    public ToolConfirmationMiddleware(
            ToolConfirmationCoordinator coordinator,
            @Lazy DataSessionService sessionService,
            RuntimeConnectorSupport runtimeConnectorSupport) {
        this(coordinator, sessionService, runtimeConnectorSupport, null);
    }

    public ToolConfirmationMiddleware(
            ToolConfirmationCoordinator coordinator,
            @Lazy DataSessionService sessionService,
            RuntimeConnectorSupport runtimeConnectorSupport,
            ToolApprovalClient toolApprovalClient) {
        this(coordinator, sessionService, runtimeConnectorSupport, toolApprovalClient, null);
    }

    @Autowired
    public ToolConfirmationMiddleware(
            ToolConfirmationCoordinator coordinator,
            @Lazy DataSessionService sessionService,
            @Autowired(required = false) RuntimeConnectorSupport runtimeConnectorSupport,
            @Autowired(required = false) ToolApprovalClient toolApprovalClient,
            @Autowired(required = false) ControlPlaneClient controlPlaneClient) {
        this.coordinator = coordinator;
        this.sessionService = sessionService;
        this.runtimeConnectorSupport = runtimeConnectorSupport;
        this.toolApprovalClient = toolApprovalClient;
        this.controlPlaneClient = controlPlaneClient;
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String basePrompt = currentPrompt == null ? "" : currentPrompt;
        if (basePrompt.contains(AskUserQuestionTool.SYSTEM_PROMPT_MARKER)) {
            return Mono.just(basePrompt);
        }
        String separator = basePrompt.isEmpty() ? "" : (basePrompt.endsWith("\n") ? "\n" : "\n\n");
        return Mono.just(basePrompt + separator + AskUserQuestionTool.SYSTEM_PROMPT_GUIDANCE);
    }

    @Override
    public Flux<AgentEvent> onActing(
            Agent agent,
            RuntimeContext ctx,
            ActingInput input,
            Function<ActingInput, Flux<AgentEvent>> next) {
        String sessionId = resolveSessionId(ctx);
        if (sessionId == null || input.toolCalls() == null || input.toolCalls().isEmpty()) {
            return next.apply(input);
        }
        PolicySet policies = resolvePolicies(sessionId);
        Toolkit toolkit = agent != null ? agent.getToolkit() : null;
        ToolRequestConfig requestConfig = ctx != null ? ctx.get(ToolRequestConfig.class) : null;
        List<ToolUseBlock> allowed = new ArrayList<>();
        List<ShortCircuitedCall> shortCircuited = new ArrayList<>();
        for (ToolUseBlock toolUse : input.toolCalls()) {
            String policy = policies.policyFor(toolUse.getName());
            if (policies.loadFailed() || POLICY_DENY.equals(policy)) {
                log.info(
                        "Tool execution denied by policy: session={}, tool={}, toolUseId={}",
                        sessionId,
                        toolUse.getName(),
                        toolUse.getId());
                shortCircuited.add(
                        new ShortCircuitedCall(
                                toolUse,
                                policies.loadFailed()
                                        ? POLICY_LOAD_DENY_MESSAGE
                                        : POLICY_DENY_MESSAGE,
                                ToolResultState.DENIED));
                continue;
            }
            if (isUnavailableInToolkit(toolkit, requestConfig, toolUse.getName())) {
                log.info(
                        "Tool execution skipped because tool is unavailable in active toolkit:"
                                + " session={}, tool={}, toolUseId={}",
                        sessionId,
                        toolUse.getName(),
                        toolUse.getId());
                shortCircuited.add(
                        new ShortCircuitedCall(
                                toolUse,
                                String.format(UNAVAILABLE_TOOL_MESSAGE_TEMPLATE, toolUse.getName()),
                                ToolResultState.ERROR));
                continue;
            }
            boolean isDynamicQuestion = AskUserQuestionTool.isAskUserQuestion(toolUse.getName());
            MainBotToolMetadata.Entry mainBotMeta =
                    MainBotToolMetadata.lookup(toolUse.getName()).orElse(null);
            ToolApprovalClient.Decision approvalDecision = null;
            if (mainBotMeta != null && toolApprovalClient != null) {
                approvalDecision =
                        toolApprovalClient.evaluate(sessionId, mainBotMeta, toolUse.getInput());
                if (approvalDecision.isDeny()) {
                    String denyMsg =
                            approvalDecision.reason() != null
                                            && !approvalDecision.reason().isBlank()
                                    ? approvalDecision.reason()
                                    : POLICY_DENY_MESSAGE;
                    shortCircuited.add(
                            new ShortCircuitedCall(toolUse, denyMsg, ToolResultState.DENIED));
                    continue;
                }
            }
            boolean requiresApproval =
                    isDynamicQuestion
                            || POLICY_ALWAYS_ASK.equals(policy)
                            || (approvalDecision != null && approvalDecision.isAsk())
                            || (mainBotMeta != null
                                    && toolApprovalClient == null
                                    && mainBotMeta.hardBoundary());
            if (requiresApproval && isBackgroundDelegatedSession(sessionId)) {
                String bgDenyReason =
                        evaluateBackgroundApproval(
                                sessionId,
                                toolUse.getName(),
                                policy,
                                mainBotMeta != null && mainBotMeta.hardBoundary(),
                                isDynamicQuestion);
                if (bgDenyReason == null) {
                    allowed.add(toolUse);
                } else {
                    shortCircuited.add(
                            new ShortCircuitedCall(toolUse, bgDenyReason, ToolResultState.DENIED));
                    log.info(
                            "Background delegation tool denied: session={}, tool={}, reason={}",
                            sessionId,
                            toolUse.getName(),
                            bgDenyReason);
                }
                continue;
            }
            if (requiresApproval) {
                Map<String, Object> toolInput =
                        mainBotMeta != null
                                ? MainBotToolMetadata.sanitizeInput(toolUse.getInput())
                                : new LinkedHashMap<>(
                                        toolUse.getInput() == null ? Map.of() : toolUse.getInput());
                if (approvalDecision != null) {
                    Map<String, Object> metaMap = new LinkedHashMap<>();
                    metaMap.put("displayName", approvalDecision.displayName());
                    metaMap.put("impactScope", approvalDecision.impactScope());
                    metaMap.put("source", approvalDecision.source());
                    metaMap.put("reason", approvalDecision.reason());
                    metaMap.put("hardBoundary", approvalDecision.hardBoundary());
                    toolInput.put("_approvalMeta", metaMap);
                }
                ToolConfirmationCoordinator.ConfirmationDecision decision =
                        coordinator.awaitDecision(
                                sessionId,
                                toolUse.getId(),
                                toolUse.getName(),
                                toolInput,
                                ctx.get(ManagedTurnContext.class));
                if (isDynamicQuestion) {
                    if (decision.allow()) {
                        shortCircuited.add(
                                new ShortCircuitedCall(
                                        toolUse,
                                        AskUserQuestionTool.MANAGED_APPROVED_FALLBACK_MESSAGE,
                                        ToolResultState.SUCCESS));
                        log.info(
                                "Dynamic question approved without explicit option: session={},"
                                        + " toolUseId={}",
                                sessionId,
                                toolUse.getId());
                    } else if (AskUserQuestionTool.isUserAnswerReason(decision.reason())) {
                        shortCircuited.add(
                                new ShortCircuitedCall(
                                        toolUse, decision.reason(), ToolResultState.SUCCESS));
                        log.info(
                                "Dynamic question answered by user: session={}, toolUseId={}",
                                sessionId,
                                toolUse.getId());
                    } else {
                        shortCircuited.add(
                                new ShortCircuitedCall(
                                        toolUse,
                                        decision.reason() != null
                                                ? decision.reason()
                                                : HUMAN_DENY_MESSAGE,
                                        ToolResultState.DENIED));
                        log.info(
                                "Dynamic question aborted or denied: session={}, toolUseId={}",
                                sessionId,
                                toolUse.getId());
                    }
                } else if (decision.allow()) {
                    allowed.add(toolUse);
                } else {
                    shortCircuited.add(
                            new ShortCircuitedCall(
                                    toolUse,
                                    decision.reason() != null
                                            ? decision.reason()
                                            : HUMAN_DENY_MESSAGE,
                                    ToolResultState.DENIED));
                    log.info(
                            "Tool execution denied: session={}, tool={}, toolUseId={}",
                            sessionId,
                            toolUse.getName(),
                            toolUse.getId());
                }
            } else if (POLICY_ALWAYS_ALLOW.equals(policy)) {
                allowed.add(toolUse);
            } else {
                // Unknown/null policy values are configuration errors, never implicit grants.
                shortCircuited.add(
                        new ShortCircuitedCall(
                                toolUse, INVALID_POLICY_DENY_MESSAGE, ToolResultState.DENIED));
                log.warn(
                        "Tool execution denied due to invalid policy: session={}, tool={},"
                                + " toolUseId={}, policy={}",
                        sessionId,
                        toolUse.getName(),
                        toolUse.getId(),
                        policy);
            }
        }
        if (shortCircuited.isEmpty()) {
            return next.apply(input);
        }
        AgentState state = RuntimeContext.resolveAgentState(ctx, agent);
        Flux<AgentEvent> shortCircuitedFlux = shortCircuitedFlux(agent, state, shortCircuited);
        if (allowed.isEmpty()) {
            return shortCircuitedFlux;
        }
        return shortCircuitedFlux.concatWith(next.apply(new ActingInput(allowed)));
    }

    private static boolean isUnavailableInToolkit(
            Toolkit toolkit, ToolRequestConfig requestConfig, String toolName) {
        if (toolkit == null || toolName == null || toolName.isBlank()) {
            return false;
        }
        return toolkit.getTool(toolName, requestConfig) == null;
    }

    private static Flux<AgentEvent> shortCircuitedFlux(
            Agent agent, AgentState state, List<ShortCircuitedCall> shortCircuited) {
        return Flux.defer(
                () -> {
                    List<AgentEvent> events = new ArrayList<>();
                    for (ShortCircuitedCall item : shortCircuited) {
                        ToolUseBlock call = item.call();
                        ToolResultBlock result =
                                ToolResultBlock.text(item.message())
                                        .withIdAndName(call.getId(), call.getName())
                                        .withState(item.state());
                        Msg message =
                                ToolResultMessageBuilder.buildToolResultMsg(
                                        result, call, agent.getName());
                        state.contextMutable().add(message);
                        events.add(
                                new ToolResultStartEvent(
                                        state.getReplyId(), call.getId(), call.getName()));
                        events.add(
                                new ToolResultTextDeltaEvent(
                                        state.getReplyId(),
                                        call.getId(),
                                        call.getName(),
                                        item.message()));
                        events.add(
                                new ToolResultEndEvent(
                                        state.getReplyId(),
                                        call.getId(),
                                        call.getName(),
                                        item.state()));
                    }
                    return Flux.fromIterable(events);
                });
    }

    private record ShortCircuitedCall(ToolUseBlock call, String message, ToolResultState state) {}

    private PolicySet resolvePolicies(String sessionId) {
        try {
            SessionResolveResult resolved = sessionService.resolve(sessionId);
            if (resolved == null
                    || resolved.session() == null
                    || resolved.agentSnapshot() == null
                    || resolved.agentSnapshot().isEmpty()) {
                log.warn(
                        "Control-plane snapshot missing while resolving policies for {}",
                        sessionId);
                return PolicySet.failed();
            }
            AgentVersionSnapshot snapshot =
                    JSON_MAPPER.convertValue(resolved.agentSnapshot(), AgentVersionSnapshot.class);
            if (runtimeConnectorSupport != null
                    && resolved.session().agentId() != null
                    && !resolved.session().agentId().isBlank()) {
                snapshot =
                        runtimeConnectorSupport.mergeEnabledConnectorPolicies(resolved, snapshot);
            }
            return policySet(snapshot.tools());
        } catch (Exception ex) {
            log.warn("Could not resolve policies for session {}: {}", sessionId, ex.getMessage());
            return PolicySet.failed();
        }
    }

    private static PolicySet policySet(List<AgentSpecTypes.AgentToolset> tools) {
        String defaultPolicy = POLICY_ALWAYS_ALLOW;
        if (tools != null) {
            for (AgentSpecTypes.AgentToolset toolset : tools) {
                if (toolset == null || !AgentSpecTypes.TOOLSET_AGENT.equals(toolset.type())) {
                    continue;
                }
                if (toolset.defaultConfig() != null
                        && toolset.defaultConfig().permissionPolicy() != null
                        && toolset.defaultConfig().permissionPolicy().type() != null) {
                    defaultPolicy = toolset.defaultConfig().permissionPolicy().type();
                }
                if (toolset.defaultConfig() != null
                        && Boolean.FALSE.equals(toolset.defaultConfig().enabled()))
                    defaultPolicy = POLICY_DENY;
            }
        }
        return new PolicySet(defaultPolicy, AgentSpecCodec.toPermissionPolicyMap(tools), false);
    }

    private record PolicySet(
            String defaultPolicy, Map<String, String> overrides, boolean loadFailed) {

        static PolicySet failed() {
            return new PolicySet(POLICY_DENY, Map.of(), true);
        }

        String policyFor(String toolName) {
            if (overrides.containsKey(toolName)) return overrides.get(toolName);
            int separator = toolName.indexOf("__");
            if (separator > 0) {
                return overrides.getOrDefault(
                        toolName.substring(0, separator) + "__*", POLICY_ALWAYS_ASK);
            }
            return defaultPolicy;
        }
    }

    private boolean isBackgroundDelegatedSession(String sessionId) {
        if (controlPlaneClient == null || sessionId == null || sessionId.isBlank()) {
            return false;
        }
        Boolean cached = delegatedSessionCache.get(sessionId);
        if (cached != null) {
            return cached;
        }
        try {
            String raw =
                    controlPlaneClient.callDelegationApi(
                            "GET",
                            "/api/internal/plaza/sessions/" + sessionId + "/delegation-context",
                            null);
            boolean isDeleg = JSON_MAPPER.readTree(raw).path("isDelegated").asBoolean(false);
            if (delegatedSessionCache.size() > 1024) {
                delegatedSessionCache.clear();
            }
            delegatedSessionCache.put(sessionId, isDeleg);
            return isDeleg;
        } catch (Exception ex) {
            return false;
        }
    }

    /**
     * Returns null if allowed by originating user's approval settings in background delegation, or
     * a non-null denial reason if it requires interactive approval or hits a hard boundary.
     */
    private String evaluateBackgroundApproval(
            String sessionId,
            String toolName,
            String policy,
            boolean hardBoundary,
            boolean isDynamicPrompt) {
        if (isDynamicPrompt) {
            return "后台派活会话无法向用户弹窗提问，已拒绝执行该工具。";
        }
        if (hardBoundary) {
            return "后台派活会话不允许绕过安全红线工具：" + toolName;
        }
        if (controlPlaneClient == null) {
            return "后台派活会话无法核验发起用户审批设置，按安全默认策略拒绝执行：" + toolName;
        }
        try {
            Map<String, Object> body = new LinkedHashMap<>();
            body.put("sessionId", sessionId);
            body.put("toolName", toolName);
            body.put("policy", policy == null ? "" : policy);
            body.put("hardBoundary", hardBoundary);
            body.put("isDynamicPrompt", isDynamicPrompt);
            String raw =
                    controlPlaneClient.callDelegationApi(
                            "POST", "/api/internal/plaza/tool-approval/evaluate-background", body);
            com.fasterxml.jackson.databind.JsonNode node = JSON_MAPPER.readTree(raw);
            if ("allow".equalsIgnoreCase(node.path("decision").asText(""))) {
                return null;
            }
            String reason = node.path("reason").asText("");
            return reason.isBlank() ? "后台派活会话需「先询问」确认，已自动拒绝执行：" + toolName : reason;
        } catch (Exception ex) {
            return "后台派活会话审批核验失败，按安全默认策略拒绝执行：" + toolName;
        }
    }

    private static String resolveSessionId(RuntimeContext ctx) {
        if (ctx == null) {
            return null;
        }
        var identity = ctx.get(io.agentscope.builder.web.managed.ManagedSessionIdentity.class);
        if (identity != null) return identity.sessionId();
        if (ctx.getSessionId() != null) {
            return ctx.getSessionId();
        }
        return ctx.getUserId();
    }
}
