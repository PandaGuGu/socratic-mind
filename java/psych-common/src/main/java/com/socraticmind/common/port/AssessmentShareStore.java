package com.socraticmind.common.port;

import java.time.Instant;
import java.util.Optional;

/**
 * 量表报告的一次性分享链接。
 *
 * <p>与 {@link ShareLinkStore} 同一套规则（只存摘要、只能看一次、可撤回、最多 7 天），
 * 但指向的对象不同：那边是"一轮对话"，这边是"一次施测与它的逐题作答"。
 * 不合并成一张表的理由和审核表一样：{@code session_id} 与 {@code run_id}
 * 表达的是两种记录，硬塞一个可空列会让"这条链接到底指向什么"变成需要判断的事。
 */
public interface AssessmentShareStore {

    record Link(String tokenHash, String runId, String ownerUserId,
                Instant createdAt, Instant expiresAt, Instant usedAt, Instant revokedAt) {

        public boolean usable(Instant now) {
            return usedAt == null && revokedAt == null && expiresAt.isAfter(now);
        }
    }

    void save(Link link);

    Optional<Link> find(String tokenHash);

    boolean markUsed(String tokenHash, Instant at);

    int revokeByRun(String runId, String ownerUserId, Instant at);
}
