package com.socraticmind.infrastructure.alert;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.alert.AlertNotice;
import com.socraticmind.common.alert.AlertNotifier;
import com.socraticmind.common.alert.AlertSendResult;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.HexFormat;

/**
 * 通用 webhook 通道：企业微信机器人、钉钉、自建告警网关都能接。
 *
 * 为什么默认不发短信/不外呼：那需要服务商资质与实名通道，写一个假实现比不写更糟——
 * 演示时"通知成功"、真实部署时没人收到。这里把边界说清楚：
 * 配了 webhook 就是真发；没配就是 SKIPPED，页面与后台都显示"没配通道"，不假装成功。
 *
 * 三条硬约束：
 * 1. **不发聊天原文**。payload 只有会话指针、规则、时间与用户自己写的那段求助话；
 * 2. **默认不发完整手机号**。号码只用于"发到哪儿"这件事本身由通道决定；
 *    webhook 是给值班系统看的，默认只带脱敏号，需要投递给联系人时由
 *    {@code psych.alert.contact-phone-visible=true} 显式打开；
 * 3. **有签名**。配了 token 就带 HMAC-SHA256，接收方可以确认"这条确实来自本系统"。
 */
@Component
public class WebhookAlertNotifier implements AlertNotifier {

    private static final Logger log = LoggerFactory.getLogger(WebhookAlertNotifier.class);

    private static final ObjectMapper JSON = new ObjectMapper();

    private final String url;
    private final String token;
    private final Duration timeout;
    private final boolean phoneVisible;
    private final HttpClient client;

    public WebhookAlertNotifier(@Value("${psych.alert.webhook-url:}") String url,
                                @Value("${psych.alert.webhook-token:}") String token,
                                @Value("${psych.alert.timeout-ms:1500}") long timeoutMs,
                                @Value("${psych.alert.contact-phone-visible:false}") boolean phoneVisible) {
        this.url = url == null ? "" : url.strip();
        this.token = token == null ? "" : token;
        this.timeout = Duration.ofMillis(Math.max(200, Math.min(timeoutMs, 10_000)));
        this.phoneVisible = phoneVisible;
        this.client = HttpClient.newBuilder()
                .connectTimeout(Duration.ofMillis(Math.min(1000, this.timeout.toMillis())))
                .build();
    }

    @Override
    public String channel() {
        return "webhook";
    }

    @Override
    public boolean available() {
        return !url.isEmpty();
    }

    /**
     * 目标摘要：端点 URL 的 SHA-256。
     * 用摘要而不是明文，是为了让"同一条告警发往同一个端点"可判重，
     * 同时库被读走时不额外泄露内部告警地址（地址里常带机器人 key）。
     */
    @Override
    public String targetKey() {
        return url.isEmpty() ? "none" : sha256(url);
    }

    @Override
    public String targetMasked() {
        if (url.isEmpty()) return "未配置通道";
        try {
            URI uri = URI.create(url);
            return uri.getHost() == null ? "已配置端点" : uri.getHost();
        } catch (IllegalArgumentException e) {
            return "端点格式无效";
        }
    }

    @Override
    public AlertSendResult send(AlertNotice notice) {
        if (!available()) return AlertSendResult.skipped("未配置 psych.alert.webhook-url");
        try {
            String body = JSON.writeValueAsString(payload(notice));
            HttpRequest.Builder request = HttpRequest.newBuilder(URI.create(url))
                    .timeout(timeout)
                    .header("Content-Type", "application/json; charset=utf-8")
                    .POST(HttpRequest.BodyPublishers.ofString(body, StandardCharsets.UTF_8));
            if (!token.isEmpty()) {
                request.header("X-Psych-Signature", "sha256=" + hmac(body));
            }
            HttpResponse<String> response = client.send(request.build(),
                    HttpResponse.BodyHandlers.ofString(StandardCharsets.UTF_8));
            if (response.statusCode() / 100 == 2) return AlertSendResult.sent();
            return AlertSendResult.failed("HTTP " + response.statusCode()
                    + (response.body() == null || response.body().isBlank() ? "" : "：" + shorten(response.body())));
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return AlertSendResult.failed("发送被中断");
        } catch (Exception e) {
            log.warn("告警投递失败 alert={} channel={}", notice.alertId(), channel(), e);
            return AlertSendResult.failed(e.getClass().getSimpleName()
                    + (e.getMessage() == null ? "" : "：" + e.getMessage()));
        }
    }

    private Map<String, Object> payload(AlertNotice n) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("source", "socratic-mind");
        body.put("event", n.event());
        body.put("alertId", n.alertId());
        body.put("sessionId", n.sessionId());
        body.put("kind", n.kind());
        body.put("rule", n.rule());
        body.put("at", n.at() == null ? null : n.at().toString());
        if (n.toContact()) {
            Map<String, Object> contact = new LinkedHashMap<>();
            contact.put("name", n.contactName());
            contact.put("relation", n.contactRelation());
            contact.put("phone", phoneVisible ? n.contactPhone() : mask(n.contactPhone()));
            body.put("contact", contact);
            body.put("message", n.message());
        }
        return body;
    }

    private String hmac(String body) throws Exception {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(token.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
        return HexFormat.of().formatHex(mac.doFinal(body.getBytes(StandardCharsets.UTF_8)));
    }

    private static String sha256(String value) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            return HexFormat.of().formatHex(md.digest(value.getBytes(StandardCharsets.UTF_8)));
        } catch (Exception e) {
            throw new IllegalStateException("SHA-256 不可用", e);
        }
    }

    /** 与前端一致的脱敏：前 3 后 2，中间固定四个星号。 */
    static String mask(String phone) {
        if (phone == null || phone.isBlank()) return null;
        return phone.length() >= 7
                ? phone.substring(0, 3) + "****" + phone.substring(phone.length() - 2)
                : phone;
    }

    private static String shorten(String text) {
        String t = text.replaceAll("\\s+", " ").strip();
        return t.length() <= 120 ? t : t.substring(0, 120) + "…";
    }
}
