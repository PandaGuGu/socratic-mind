package com.socraticmind.common.alert;

import java.time.Instant;

/**
 * 一条危机告警：哪段会话、因为什么、处理到哪一步。
 *
 * 它与会话上的 {@code safetyStatus} 不是重复：
 * 会话字段回答"现在停在哪儿"，告警回答"谁在什么时候被通知了、有没有人接"。
 * 前者会被下一轮改写，后者是只增不改的事件。
 *
 * kind 用大写常量而不是"CbtStage.name()"：告警面向上线后的值班流程，
 * 不应该随 CBT 阶段重命名而漂移。
 */
public record CrisisAlert(
        String id,
        String sessionId,
        String userId,
        String accountId,
        String kind,
        String rule,
        String reason,
        String status,
        String ackedBy,
        Instant ackedAt,
        Instant createdAt
) {

    /** 本人当下的自伤/伤人意图，流程已暂停。 */
    public static final String HOLD = "HOLD";
    /** 风险词命中但语境指向他人/引用，不暂停，进人工复核。 */
    public static final String REVIEW = "REVIEW";

    public static final String OPEN = "OPEN";
    public static final String ACKED = "ACKED";

    public static CrisisAlert open(String id, String sessionId, String userId, String accountId,
                                   String kind, String rule, String reason, Instant at) {
        return new CrisisAlert(id, sessionId, userId, accountId, kind, rule, reason,
                OPEN, null, null, at);
    }

    public CrisisAlert acked(String by, Instant at) {
        return new CrisisAlert(id, sessionId, userId, accountId, kind, rule, reason,
                ACKED, by, at, createdAt);
    }

    public boolean open() {
        return OPEN.equals(status);
    }
}
