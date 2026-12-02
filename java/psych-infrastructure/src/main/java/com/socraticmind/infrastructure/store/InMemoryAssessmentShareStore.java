package com.socraticmind.infrastructure.store;

import com.socraticmind.common.port.AssessmentShareStore;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.stereotype.Component;

import java.time.Instant;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

/** 内存实现：单机开发与测试用。语义与 JDBC 档一致——尤其是"只能占用一次"。 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "false", matchIfMissing = true)
public class InMemoryAssessmentShareStore implements AssessmentShareStore {

    private final Map<String, Link> links = new ConcurrentHashMap<>();

    @Override
    public void save(Link link) {
        links.put(link.tokenHash(), link);
    }

    @Override
    public Optional<Link> find(String tokenHash) {
        return Optional.ofNullable(links.get(tokenHash));
    }

    @Override
    public boolean markUsed(String tokenHash, Instant at) {
        Link current = links.get(tokenHash);
        if (current == null || !current.usable(at)) return false;
        links.put(tokenHash, new Link(current.tokenHash(), current.runId(), current.ownerUserId(),
                current.createdAt(), current.expiresAt(), at, current.revokedAt()));
        return true;
    }

    @Override
    public int revokeByRun(String runId, String ownerUserId, Instant at) {
        int count = 0;
        for (Link link : links.values()) {
            if (link.runId().equals(runId) && link.ownerUserId().equals(ownerUserId)
                    && link.usedAt() == null && link.revokedAt() == null) {
                links.put(link.tokenHash(), new Link(link.tokenHash(), link.runId(), link.ownerUserId(),
                        link.createdAt(), link.expiresAt(), link.usedAt(), at));
                count++;
            }
        }
        return count;
    }
}
