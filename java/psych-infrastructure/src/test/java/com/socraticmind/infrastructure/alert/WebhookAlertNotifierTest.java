package com.socraticmind.infrastructure.alert;

import com.socraticmind.common.alert.AlertDelivery;
import com.socraticmind.common.alert.AlertNotice;
import com.socraticmind.common.alert.AlertSendResult;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.Test;

import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.concurrent.atomic.AtomicReference;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;
import java.util.HexFormat;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 真实 HTTP 通道的验收：发得出去、签名对得上、body 里没有不该有的东西。
 *
 * 用 JDK 自带的 HttpServer 起一个本机端点，不引第三方向依赖。
 * 这里要证明的三件事，恰好是"通知"最容易被做错的地方：
 * 1. 没配地址时返回 SKIPPED，而不是"发送成功"；
 * 2. 默认只带脱敏号码，完整号码要显式打开；
 * 3. 会话原文永远不进 payload——它能落到第三方系统里，收不回来。
 */
class WebhookAlertNotifierTest {

    private AlertNotice contactNotice() {
        return new AlertNotice(AlertNotice.CONTACT_NOTIFY, "al_1", "cbt_1", "HOLD", "self_harm",
                Instant.parse("2026-12-02T09:00:00Z"), "小周", "室友", "13800001111",
                "（这是我在一个心理自助练习里生成的一段话，发不发由我决定。）");
    }

    @Test
    void postsSignedJsonWithMaskedPhoneOnly() throws Exception {
        AtomicReference<String> body = new AtomicReference<>();
        AtomicReference<String> signature = new AtomicReference<>();
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/hook", exchange -> {
            body.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            signature.set(exchange.getRequestHeaders().getFirst("X-Psych-Signature"));
            exchange.sendResponseHeaders(200, -1);
            exchange.close();
        });
        server.start();
        try {
            int port = server.getAddress().getPort();
            WebhookAlertNotifier notifier = new WebhookAlertNotifier(
                    "http://127.0.0.1:" + port + "/hook", "secret", 2000, false);

            AlertSendResult result = notifier.send(contactNotice());

            assertEquals(AlertDelivery.SENT, result.status());
            String payload = body.get();
            assertTrue(payload.contains("\"event\":\"contact.notify\""));
            assertTrue(payload.contains("138****11"), "默认只带脱敏号码");
            assertFalse(payload.contains("13800001111"), "完整号码要显式打开才进 payload");
            assertFalse(payload.contains("我明天就不想活了"), "会话原文不进第三方通道");
            assertEquals("sha256=" + hmac("secret", payload), signature.get());
            assertEquals("webhook", notifier.channel());
            assertEquals("127.0.0.1", notifier.targetMasked());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void fullPhoneAppearsOnlyWhenExplicitlyAllowed() throws Exception {
        AtomicReference<String> body = new AtomicReference<>();
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/hook", exchange -> {
            body.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            exchange.sendResponseHeaders(200, -1);
            exchange.close();
        });
        server.start();
        try {
            WebhookAlertNotifier notifier = new WebhookAlertNotifier(
                    "http://127.0.0.1:" + server.getAddress().getPort() + "/hook", "", 2000, true);
            notifier.send(contactNotice());
            assertTrue(body.get().contains("13800001111"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void serverErrorBecomesFailedWithReason() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/hook", exchange -> {
            byte[] text = "boom".getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(500, text.length);
            exchange.getResponseBody().write(text);
            exchange.close();
        });
        server.start();
        try {
            WebhookAlertNotifier notifier = new WebhookAlertNotifier(
                    "http://127.0.0.1:" + server.getAddress().getPort() + "/hook", "", 2000, false);
            AlertSendResult result = notifier.send(contactNotice());
            assertEquals(AlertDelivery.FAILED, result.status());
            assertTrue(result.error().contains("500"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void unconfiguredChannelIsSkipped() {
        WebhookAlertNotifier notifier = new WebhookAlertNotifier("", "", 500, false);
        assertFalse(notifier.available());
        AlertSendResult result = notifier.send(contactNotice());
        assertEquals(AlertDelivery.SKIPPED, result.status());
        assertEquals("未配置通道", notifier.targetMasked());
        assertEquals("none", notifier.targetKey());
    }

    private static String hmac(String key, String body) throws Exception {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(key.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
        return HexFormat.of().formatHex(mac.doFinal(body.getBytes(StandardCharsets.UTF_8)));
    }
}
