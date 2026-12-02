package com.socraticmind.infrastructure.store;

import com.socraticmind.common.alert.AlertDelivery;
import com.socraticmind.common.alert.CrisisAlert;
import org.junit.jupiter.api.Test;

import javax.sql.DataSource;
import java.time.Instant;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 告警落库的两条关键语义：
 * 1. 同一段会话 + 同一风险等级只建一条告警（唯一索引兜底，不是应用层先查）；
 * 2. 一次投递只留一行，重试更新 attempts，而不是追加"又发了一次"。
 */
class MyBatisCrisisAlertStoreTest {

    private CrisisAlert alert(String id, String sessionId, String kind) {
        return CrisisAlert.open(id, sessionId, "u-1", null, kind, "self_harm", "命中规则", Instant.now());
    }

    @Test
    void saveIfAbsentReturnsTheFirstOne() {
        DataSource ds = MyBatisTestSupport.dataSource("alert");
        MyBatisCrisisAlertStore store = MyBatisTestSupport.alertStore(ds);

        CrisisAlert first = store.saveIfAbsent(alert("al_1", "s_1", CrisisAlert.HOLD));
        CrisisAlert second = store.saveIfAbsent(alert("al_2", "s_1", CrisisAlert.HOLD));

        assertEquals("al_1", first.id());
        assertEquals("al_1", second.id(), "第二个调用者必须拿到已存在的那条，否则会重复通知");
        assertEquals(1, store.findRecent(10).size());
    }

    @Test
    void differentKindIsADifferentAlert() {
        DataSource ds = MyBatisTestSupport.dataSource("alert");
        MyBatisCrisisAlertStore store = MyBatisTestSupport.alertStore(ds);
        store.saveIfAbsent(alert("al_1", "s_1", CrisisAlert.REVIEW));
        store.saveIfAbsent(alert("al_2", "s_1", CrisisAlert.HOLD));
        assertEquals(2, store.findRecent(10).size());
    }

    @Test
    void ackMovesTheAlertOutOfTheOpenQueue() {
        DataSource ds = MyBatisTestSupport.dataSource("alert");
        MyBatisCrisisAlertStore store = MyBatisTestSupport.alertStore(ds);
        store.saveIfAbsent(alert("al_1", "s_1", CrisisAlert.HOLD));

        store.ack("al_1", "值班小周", Instant.parse("2026-12-02T10:00:00Z"));

        CrisisAlert acked = store.findBySessionAndKind("s_1", CrisisAlert.HOLD).orElseThrow();
        assertEquals(CrisisAlert.ACKED, acked.status());
        assertEquals("值班小周", acked.ackedBy());
        assertFalse(acked.open());
    }

    @Test
    void deliveryRowIsUpdatedNotDuplicated() {
        DataSource ds = MyBatisTestSupport.dataSource("alert");
        MyBatisCrisisAlertStore store = MyBatisTestSupport.alertStore(ds);
        store.saveIfAbsent(alert("al_1", "s_1", CrisisAlert.HOLD));

        AlertDelivery pending = AlertDelivery.pending("dl_1", "al_1", "webhook",
                "target", "hooks.example.com", AlertDelivery.AUTO, Instant.now());
        store.saveDelivery(pending);
        store.updateDelivery(pending.attempted(AlertDelivery.FAILED, "HTTP 500", Instant.now()));

        AlertDelivery after = store.findDelivery("al_1", "webhook", "target", AlertDelivery.AUTO).orElseThrow();
        assertEquals(1, after.attempts());
        assertEquals("HTTP 500", after.lastError());
        assertEquals(1, store.findDeliveries("al_1").size(), "重试是更新这一行，不是再加一行");
    }

    @Test
    void sentDeliverySurvivesACrossKindLookup() {
        DataSource ds = MyBatisTestSupport.dataSource("alert");
        MyBatisCrisisAlertStore store = MyBatisTestSupport.alertStore(ds);
        store.saveIfAbsent(alert("al_1", "s_1", CrisisAlert.HOLD));

        AlertDelivery pending = AlertDelivery.pending("dl_1", "al_1", "webhook",
                "target", "hooks.example.com", AlertDelivery.AUTO, Instant.now());
        store.saveDelivery(pending);
        store.updateDelivery(pending.attempted(AlertDelivery.SENT, null, Instant.now()));

        List<AlertDelivery> deliveries = store.findDeliveries("al_1");
        assertTrue(deliveries.get(0).sent());
    }
}
