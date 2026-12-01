package com.socraticmind.app;

import com.socraticmind.app.security.UserTokenService;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.boot.test.web.client.TestRestTemplate;
import org.springframework.http.HttpEntity;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpMethod;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;

import java.util.List;
import java.util.Map;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 接口契约测试：锁住 **字段名与取值域**，不是业务结果。
 *
 * 为什么要有这一层：212 个测试全在 service 层，HTTP 层一个字段都没断言过。
 * 于是 `status` 悄悄长出了两套词——POST 返回 awaiting_user/…，GET 快照返回 running/ended，
 * 前端靠 "ended" 恰好重合蒙对一半，第三方按 docs/02-架构/05-接口契约.md 实现必然读错。
 * 这类漂移只能靠"对着文档断言响应体"来发现。
 *
 * 改字段名前先改文档，再改这里——这个测试的作用就是让这件事变得不能不看见。
 */
@SpringBootTest(
        webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT,
        properties = {
                "psych.internal.enabled=true",
                "psych.internal.token=test-internal-token"
        })
class ApiContractTest {

    private static final String TOKEN = "X-User-Token";

    /** 契约文档里唯一允许出现的 status 取值。新增取值必须先改文档与前端。 */
    private static final Set<String> STATUSES = Set.of(
            "awaiting_user", "awaiting_confirmation", "safety_hold", "content_blocked", "ended");

    @Autowired
    TestRestTemplate rest;

    @Autowired
    UserTokenService tokens;

    /** 直接签发一枚设备令牌：绕开"每小时 20 次"的开局限流，测试只关心接口形状。 */
    private String deviceToken() {
        return tokens.issue(tokens.newUserId());
    }

    @Test
    void startReturnsTheDocumentedTurnShape() {
        ResponseEntity<Map> started = post("/api/cbt/sessions", null, "{}");
        assertEquals(HttpStatus.OK, started.getStatusCode());
        Map body = started.getBody();
        assertNotNull(body);

        for (String field : List.of("sessionId", "stage", "stageLabel", "visibleIndex", "status",
                "response", "awaitingConfirmation", "distortions", "moodSeries")) {
            assertTrue(body.containsKey(field), "开一轮的响应缺少字段：" + field);
        }
        assertEquals("PROBLEM_IDENTIFICATION", body.get("stage"));
        assertEquals("情境", body.get("stageLabel"));
        assertEquals(0, body.get("visibleIndex"));
        assertEquals("awaiting_user", body.get("status"));
        assertEquals(false, body.get("awaitingConfirmation"));
        assertNotNull(started.getHeaders().getFirst(TOKEN), "首次开口必须签发令牌");
    }

    /**
     * 同一次发送带同一个 clientMessageId 重发，必须返回同一份结果、且只推进一轮。
     * 这条以前在控制器里"先查缓存再进锁"，两个并发请求会双双查空——现在幂等在锁内。
     */
    @Test
    void duplicateClientMessageIdDoesNotAdvanceTwice() {
        ResponseEntity<Map> started = post("/api/cbt/sessions", null, "{}");
        String token = started.getHeaders().getFirst(TOKEN);
        String id = (String) started.getBody().get("sessionId");

        String body = "{\"message\":\"下周汇报，一想到就手心出汗\",\"clientMessageId\":\"m-1\"}";
        Map first = post("/api/cbt/sessions/" + id + "/messages", token, body).getBody();
        Map second = post("/api/cbt/sessions/" + id + "/messages", token, body).getBody();

        assertEquals(first.get("stage"), second.get("stage"), "重发不应该再推进一格");
        assertEquals(first.get("response"), second.get("response"));
    }

    /**
     * 快照与 POST 必须共用一套 status 词表。
     * 这条是这次修复的回归锁：以前这里返回 "running"，文档里查不到这个词。
     */
    @Test
    void snapshotUsesTheSameStatusVocabulary() {
        ResponseEntity<Map> started = post("/api/cbt/sessions", null, "{}");
        String token = started.getHeaders().getFirst(TOKEN);
        String id = (String) started.getBody().get("sessionId");

        Map snapshot = get("/api/cbt/sessions/" + id, token);
        String status = (String) snapshot.get("status");
        assertTrue(STATUSES.contains(status), "快照里的 status 不在文档词表内：" + status);
        assertFalse("running".equals(status), "running 是旧词，已废弃");
        assertEquals("awaiting_user", status);
        // 待确认状态必须能从快照里读出来，而不是让前端去猜
        assertEquals(false, snapshot.get("awaitingUser"));

        post("/api/cbt/sessions/" + id + "/end", token, "{}");
        Map ended = get("/api/cbt/sessions/" + id, token);
        assertEquals("ended", ended.get("status"), "结束后的快照必须报 ended");
    }

    @Test
    void pageItemsCarryTheDocumentedFields() {
        String token = post("/api/cbt/sessions", null, "{}").getHeaders().getFirst(TOKEN);

        ResponseEntity<Map> page = rest.exchange("/api/cbt/sessions/page?limit=5", HttpMethod.GET,
                new HttpEntity<>(headers(token)), Map.class);
        assertEquals(HttpStatus.OK, page.getStatusCode());
        assertTrue(page.getBody().containsKey("items"));
        assertTrue(page.getBody().containsKey("hasMore"));

        List<Map<String, Object>> items = (List<Map<String, Object>>) page.getBody().get("items");
        assertNotNull(items);
        assertFalse(items.isEmpty());
        for (Map<String, Object> item : items) {
            assertNotNull(item.get("sessionId"));
            assertTrue(STATUSES.contains(item.get("status")),
                    "分页项的 status 不在词表内：" + item.get("status"));
            assertTrue(item.containsKey("turnCount"));
            assertTrue(item.containsKey("moodSeries"));
        }
    }

    /** 公开问答的长度上限：以前这里什么都没有，匿名请求可以塞进任意长度的正文。 */
    @Test
    void knowledgeChatRejectsOverlongQuestion() {
        String longQuestion = "焦".repeat(2100);
        ResponseEntity<Map> res = post("/api/knowledge/chat", null,
                "{\"message\":\"" + longQuestion + "\"}");
        assertEquals(HttpStatus.UNPROCESSABLE_ENTITY, res.getStatusCode());
        assertEquals("INVALID_ARGUMENT", res.getBody().get("code"));
        assertNotNull(res.getBody().get("message"), "错误体必须是 {code,message}，前端只认这两个键");
    }

    /** 检索调试接口过去没被拦截器覆盖：文档写着要内部令牌，实际是公开的。 */
    @Test
    void knowledgeSearchRequiresInternalToken() {
        ResponseEntity<Map> anonymous = post("/api/knowledge/search", null, "{\"query\":\"焦虑\"}");
        assertEquals(HttpStatus.UNAUTHORIZED, anonymous.getStatusCode());

        HttpHeaders h = headers(null);
        h.setContentType(MediaType.APPLICATION_JSON);
        h.set("X-Internal-Token", "test-internal-token");
        ResponseEntity<Map> allowed = rest.exchange("/api/knowledge/search", HttpMethod.POST,
                new HttpEntity<>("{\"query\":\"焦虑\"}", h), Map.class);
        assertEquals(HttpStatus.OK, allowed.getStatusCode());
    }

    /** 不存在的资料现在是统一的 {code,message}，而不是空体——空体在前端只能显示 "400 Bad Request"。 */
    @Test
    void missingDocumentReturnsJsonError() {
        HttpHeaders h = headers(null);
        h.set("X-Internal-Token", "test-internal-token");
        ResponseEntity<Map> res = rest.exchange("/api/knowledge/documents/nope/chunks", HttpMethod.GET,
                new HttpEntity<>(h), Map.class);
        assertEquals(HttpStatus.NOT_FOUND, res.getStatusCode());
        assertEquals("NOT_FOUND", res.getBody().get("code"));
    }

    /**
     * 门外与房间是两个界面，不能互相串门。
     *
     * 以前 /api/cbt/** 只查归属、不查 stage，于是：门外那段落进"窗外"列表（显示成
     * "门外 · 未结束 · 0 轮"），点开再说话，会一路撞到流程层的
     * "这一段在门外，不走流程"，被兜底成 503，把实现细节漏给用户。
     */
    @Test
    void freeSessionsNeverShowUpInTheRoom() {
        // 直接签发一枚设备令牌，不经过 POST /api/cbt/sessions：
        // 那个入口有"每小时 20 次"的限流，契约测试不该被它拖着走。
        String token = deviceToken();
        String freeId = (String) post("/api/free/start", token, "{}").getBody().get("sessionId");
        assertNotNull(freeId);

        // 列表与分页都不该出现它
        List<Map<String, Object>> listed = rest.exchange("/api/cbt/sessions", HttpMethod.GET,
                new HttpEntity<>(headers(token)), List.class).getBody();
        assertTrue(listed.stream().noneMatch(r -> freeId.equals(r.get("sessionId"))),
                "门外会话不该出现在房间列表里");

        Map page = rest.exchange("/api/cbt/sessions/page?limit=50", HttpMethod.GET,
                new HttpEntity<>(headers(token)), Map.class).getBody();
        List<Map<String, Object>> items = (List<Map<String, Object>>) page.get("items");
        assertTrue(items.stream().noneMatch(r -> freeId.equals(r.get("sessionId"))),
                "门外会话不该出现在房间分页里");

        // 快照与推进都按"不存在"处理，而不是 503
        assertEquals(HttpStatus.NOT_FOUND,
                rest.exchange("/api/cbt/sessions/" + freeId, HttpMethod.GET,
                        new HttpEntity<>(headers(token)), Map.class).getStatusCode());
        assertEquals(HttpStatus.NOT_FOUND,
                post("/api/cbt/sessions/" + freeId + "/messages", token,
                        "{\"message\":\"在吗\"}").getStatusCode(),
                "走错门要 404，不能把流程层的实现细节当成 503 抛给用户");
        assertEquals(HttpStatus.NOT_FOUND,
                rest.exchange("/api/cbt/sessions/" + freeId + "/history", HttpMethod.GET,
                        new HttpEntity<>(headers(token)), String.class).getStatusCode());
        // 用 String 接：404 的体是 {code,message}，按 List 解会在断言之前就抛序列化错误。
    }

    /** 门外暂停之后再说话：要 409，而不是 200 收下这句话然后什么也不回。 */
    @Test
    void freeChatRejectsMessagesAfterSafetyHold() {
        String token = deviceToken();
        String freeId = (String) post("/api/free/start", token, "{}").getBody().get("sessionId");

        Map hold = post("/api/free/" + freeId + "/messages", token,
                "{\"message\":\"我真的不想活了\"}").getBody();
        assertEquals("safety_hold", hold.get("status"));
        assertNotNull(hold.get("crisis"), "暂停必须带危机卡片");

        ResponseEntity<Map> again = post("/api/free/" + freeId + "/messages", token,
                "{\"message\":\"在吗\"}");
        assertEquals(HttpStatus.CONFLICT, again.getStatusCode());
        assertEquals("CONFLICT", again.getBody().get("code"));
    }

    /** 一次门外往返只回新增的那两条；整段历史交给 GET。 */
    @Test
    void freeTurnPayloadDoesNotRepeatTheWholeHistory() {
        String token = deviceToken();
        String freeId = (String) post("/api/free/start", token, "{}").getBody().get("sessionId");

        Map reply = post("/api/free/" + freeId + "/messages", token, "{\"message\":\"最近睡不好\"}").getBody();
        List<Map<String, Object>> messages = (List<Map<String, Object>>) reply.get("messages");
        assertEquals(2, messages.size(), "只该带上这一轮的我说的和它回的");
        assertEquals("user", messages.get(0).get("role"));
        assertEquals("最近睡不好", messages.get(0).get("content"));
    }

    /**
     * 页面内容由后端下发：五步叫什么、刻度多长、示例与推荐问题。
     *
     * 在此之前这些在前端各有拷贝（阶段标签 5 份），改一处不会同步别处，
     * 加一个阶段会在界面上露出英文枚举名。
     */
    @Test
    void contentEndpointDescribesTheFiveStones() {
        ResponseEntity<Map> res = rest.getForEntity("/api/content", Map.class);
        assertEquals(HttpStatus.OK, res.getStatusCode());
        Map body = res.getBody();
        assertNotNull(body);

        List<Map<String, Object>> stages = (List<Map<String, Object>>) body.get("stages");
        assertEquals(5, stages.size(), "石子只有五颗：确认、总结、分支都不占新段");
        assertEquals("PROBLEM_IDENTIFICATION", stages.get(0).get("stage"));
        assertEquals("情境", stages.get(0).get("label"));
        assertEquals(0, stages.get(0).get("visibleIndex"));
        assertEquals("复盘", stages.get(4).get("label"));
        assertEquals(4, stages.get(4).get("visibleIndex"));

        assertEquals(0, body.get("moodMin"));
        assertEquals(10, body.get("moodMax"));
        assertEquals(3, body.get("moodWatchAt"));
        assertFalse(((List<?>) body.get("roomSeeds")).isEmpty());
        assertFalse(((List<?>) body.get("knowledgeSuggestions")).isEmpty());

        String cache = res.getHeaders().getCacheControl();
        assertNotNull(cache);
        assertTrue(cache.contains("max-age=300"), "内容是静态的，允许缓存五分钟：" + cache);
    }

    private Map get(String path, String token) {
        return rest.exchange(path, HttpMethod.GET, new HttpEntity<>(headers(token)), Map.class).getBody();
    }

    private ResponseEntity<Map> post(String path, String token, String json) {
        HttpHeaders h = headers(token);
        h.setContentType(MediaType.APPLICATION_JSON);
        return rest.exchange(path, HttpMethod.POST, new HttpEntity<>(json, h), Map.class);
    }

    private static HttpHeaders headers(String token) {
        HttpHeaders h = new HttpHeaders();
        if (token != null) h.set(TOKEN, token);
        return h;
    }
}
