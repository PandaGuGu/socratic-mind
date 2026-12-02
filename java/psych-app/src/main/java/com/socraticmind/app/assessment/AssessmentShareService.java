package com.socraticmind.app.assessment;

import com.socraticmind.common.port.AssessmentShareStore;
import com.socraticmind.common.port.AssessmentShareStore.Link;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.stereotype.Service;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.time.Instant;
import java.util.Base64;
import java.util.HexFormat;
import java.util.Optional;

/**
 * 量表报告的一次性分享：把"这一次施测"交给某一个人看。
 *
 * <p>规则与会话分享完全一致，不因为对象变了就放宽：
 * 明文 token 只返回一次、库里只有 SHA-256、只能看一次、本人可撤回、最长 7 天。
 *
 * <p>不能撤回的分享等于永久公开——所以 {@link #revoke} 是必需的，
 * 而不是"以后再说"的功能。
 */
@Service
public class AssessmentShareService {

    private static final Logger log = LoggerFactory.getLogger(AssessmentShareService.class);
    private static final int TOKEN_BYTES = 24;
    private static final int DEFAULT_HOURS = 24;
    private static final int MAX_HOURS = 24 * 7;

    public record Created(String token, Instant expiresAt) {
    }

    public record Opened(String runId, Instant expiresAt) {
    }

    private final AssessmentShareStore store;
    private final SecureRandom random = new SecureRandom();

    public AssessmentShareService(AssessmentShareStore store) {
        this.store = store;
    }

    public Created create(String runId, String ownerUserId, Integer ttlHours) {
        int hours = ttlHours == null ? DEFAULT_HOURS : Math.max(1, Math.min(ttlHours, MAX_HOURS));
        Instant now = Instant.now();
        Instant expiresAt = now.plusSeconds(hours * 3600L);

        byte[] bytes = new byte[TOKEN_BYTES];
        random.nextBytes(bytes);
        String token = Base64.getUrlEncoder().withoutPadding().encodeToString(bytes);

        store.save(new Link(hash(token), runId, ownerUserId, now, expiresAt, null, null));
        log.info("生成量表报告分享链接 run={}，{} 小时后过期", runId, hours);
        return new Created(token, expiresAt);
    }

    /** 打开一次：成功即占用；已用、过期、撤回都回 empty，不区分具体原因。 */
    public Optional<Opened> open(String token) {
        if (token == null || token.isBlank()) return Optional.empty();
        String hash = hash(token);
        Optional<Link> found = store.find(hash);
        if (found.isEmpty()) return Optional.empty();

        Link link = found.get();
        Instant now = Instant.now();
        if (!link.usable(now)) return Optional.empty();
        if (!store.markUsed(hash, now)) return Optional.empty();
        return Optional.of(new Opened(link.runId(), link.expiresAt()));
    }

    public int revoke(String runId, String ownerUserId) {
        return store.revokeByRun(runId, ownerUserId, Instant.now());
    }

    /** 与会话分享同一算法：SHA-256 十六进制，库被读走也拿不到能直接打开的链接。 */
    private static String hash(String token) {
        try {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            return HexFormat.of().formatHex(digest.digest(token.getBytes(StandardCharsets.UTF_8)));
        } catch (Exception e) {
            throw new IllegalStateException("无法计算分享令牌摘要", e);
        }
    }
}
