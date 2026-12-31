package io.agentscope.builder.web.coord;

import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.builder.web.managed.SessionTurnRunner;
import io.agentscope.builder.web.toolbus.AskUserQuestionTool;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.message.ToolResultState;
import jakarta.annotation.PostConstruct;
import jakarta.annotation.PreDestroy;
import jakarta.persistence.EntityManager;
import java.util.List;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.context.annotation.Lazy;
import org.springframework.stereotype.Component;

/**
 * Fork-only recovery: if a personal HITL answer was stored after the waiting turn died, resume the
 * session with that answer instead of leaving Chat stuck on the same question.
 */
@Component
public class ForkHitlResumeReconciler {

    private static final Logger log = LoggerFactory.getLogger(ForkHitlResumeReconciler.class);

    private final EntityManager entityManager;
    private final CoordinationStore coordinationStore;
    private final DataSessionService sessionService;
    private final SessionTurnRunner turnRunner;
    private final Set<String> resumed = ConcurrentHashMap.newKeySet();
    private final ScheduledExecutorService scheduler =
            Executors.newSingleThreadScheduledExecutor(
                    r -> {
                        Thread t = new Thread(r, "fork-hitl-resume");
                        t.setDaemon(true);
                        return t;
                    });

    public ForkHitlResumeReconciler(
            EntityManager entityManager,
            CoordinationStore coordinationStore,
            @Lazy DataSessionService sessionService,
            @Lazy SessionTurnRunner turnRunner) {
        this.entityManager = entityManager;
        this.coordinationStore = coordinationStore;
        this.sessionService = sessionService;
        this.turnRunner = turnRunner;
    }

    @PostConstruct
    public void start() {
        scheduler.scheduleAtFixedRate(this::resumeSafely, 8, 10, TimeUnit.SECONDS);
    }

    @PreDestroy
    public void stop() {
        scheduler.shutdownNow();
    }

    private void resumeSafely() {
        try {
            resumeOrphanedAnswers();
        } catch (RuntimeException ex) {
            log.warn("Fork HITL resume failed: {}", ex.getMessage());
        }
    }

    @SuppressWarnings("unchecked")
    private void resumeOrphanedAnswers() {
        List<Object[]> tickets =
                entityManager
                        .createQuery(
                                "select t.sessionId, t.toolUseId, t.toolName, t.resolvedAllow,"
                                    + " t.denyMessage, t.resolvedAt from CoordHitlTicketEntity t"
                                    + " where t.resolvedAllow is not null and t.continuationReady ="
                                    + " true and t.agentTaskId is null")
                        .setMaxResults(20)
                        .getResultList();
        for (Object[] ticket : tickets) {
            String sessionId = String.valueOf(ticket[0]);
            String toolUseId = String.valueOf(ticket[1]);
            String toolName = ticket[2] == null ? "" : String.valueOf(ticket[2]);
            Boolean resolvedAllow = (Boolean) ticket[3];
            String denyMessage = ticket[4] == null ? "" : String.valueOf(ticket[4]);
            Long resolvedAt = ticket[5] instanceof Number n ? n.longValue() : null;
            String key = sessionId + "/" + toolUseId;
            if (!resumed.add(key)) {
                continue;
            }
            if (coordinationStore.getTurnLease(sessionId).isPresent()) {
                resumed.remove(key);
                continue;
            }
            if (resolvedAt == null
                    || resolvedAt < System.currentTimeMillis() - TimeUnit.HOURS.toMillis(6)) {
                continue;
            }
            try {
                ManagedSessionDto session = sessionService.requireById(sessionId);
                String status = session.status() == null ? "" : session.status();
                if (!"running".equalsIgnoreCase(status)
                        && !"requires_action".equalsIgnoreCase(status)) {
                    continue;
                }
                String answer = answerText(resolvedAllow, denyMessage);
                ToolResultBlock block =
                        new ToolResultBlock(
                                toolUseId,
                                toolName,
                                List.of(TextBlock.builder().text(answer).build()),
                                null,
                                ToolResultState.SUCCESS);
                log.info(
                        "Resuming orphaned HITL answer: session={}, toolUseId={}",
                        sessionId,
                        toolUseId);
                turnRunner.resumeWithToolResults(session, List.of(block));
            } catch (RuntimeException ex) {
                resumed.remove(key);
                log.warn(
                        "Could not resume HITL answer: session={}, toolUseId={}, error={}",
                        sessionId,
                        toolUseId,
                        ex.getMessage());
            }
        }
    }

    private static String answerText(Boolean resolvedAllow, String denyMessage) {
        if (Boolean.TRUE.equals(resolvedAllow)) {
            return AskUserQuestionTool.MANAGED_APPROVED_FALLBACK_MESSAGE;
        }
        if (denyMessage != null && !denyMessage.isBlank()) {
            return denyMessage;
        }
        return "用户已结束该问询";
    }
}
