package com.socraticmind.infrastructure.store;

import com.socraticmind.common.account.Account;
import com.socraticmind.common.account.EmergencyContact;
import org.junit.jupiter.api.Test;

import javax.sql.DataSource;
import java.time.Instant;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 账号表的持久化语义：能存、能按邮箱找、重复邮箱被数据库挡住、登录时间能更新。
 *
 * 用 H2 的 PostgreSQL 兼容模式跑同一份 DDL：
 * "唯一索引真的生效"这件事必须在真库上验证，内存实现的 putIfAbsent 证明不了。
 */
class MyBatisAccountStoreTest {

    private DataSource db() {
        return MyBatisTestSupport.dataSource("acct");
    }

    private Account account(String id, String email) {
        return new Account(id, email, "pbkdf2-sha256$1$x$y", "小周",
                Instant.parse("2026-11-24T10:00:00Z"), null, 0, null, null);
    }

    @Test
    void savesAndFindsByEmail() {
        MyBatisAccountStore store = MyBatisTestSupport.accountStore(db());
        store.save(account("acc_1", "a@example.com"));

        Account loaded = store.findByEmail("a@example.com").orElseThrow();
        assertEquals("acc_1", loaded.id());
        assertEquals("小周", loaded.displayName());
        assertEquals(Instant.parse("2026-11-24T10:00:00Z"), loaded.createdAt());
        assertTrue(store.findById("acc_missing").isEmpty());
    }

    @Test
    void duplicateEmailIsRejectedByTheIndex() {
        MyBatisAccountStore store = MyBatisTestSupport.accountStore(db());
        store.save(account("acc_1", "a@example.com"));

        IllegalArgumentException e = assertThrows(IllegalArgumentException.class,
                () -> store.save(account("acc_2", "a@example.com")));
        assertTrue(e.getMessage().contains("已经注册"));
    }

    @Test
    void touchLoginUpdatesTimestamp() {
        MyBatisAccountStore store = MyBatisTestSupport.accountStore(db());
        store.save(account("acc_1", "a@example.com"));

        Instant login = Instant.parse("2026-11-25T08:30:00Z");
        store.touchLogin("acc_1", login);

        assertEquals(login, store.findById("acc_1").orElseThrow().lastLoginAt());
    }

    @Test
    void securityFieldsRoundTripAndBumpTheEpoch() {
        MyBatisAccountStore store = MyBatisTestSupport.accountStore(db());
        Account created = account("acc_1", "a@example.com")
                .withRecovery("pbkdf2-sha256$1$r$e");
        store.save(created);

        Account loaded = store.findById("acc_1").orElseThrow();
        assertEquals(0, loaded.tokenEpoch());
        assertEquals("pbkdf2-sha256$1$r$e", loaded.recoveryHash());

        Instant used = Instant.parse("2026-12-01T00:00:00Z");
        store.updateSecurity(loaded.withRecoveredPassword("pbkdf2-sha256$1$n$p", 3, used));

        Account after = store.findById("acc_1").orElseThrow();
        assertEquals(3, after.tokenEpoch());
        assertEquals("pbkdf2-sha256$1$n$p", after.passwordHash());
        assertEquals(used, after.recoveryUsedAt());
        assertEquals("a@example.com", after.email(), "改安全字段不能碰邮箱");
    }

    /** 联系人读写独立于安全字段：存联系人不能顺手改口令或邮箱。 */
    @Test
    void contactRoundTripsWithoutTouchingSecurity() {
        MyBatisAccountStore store = MyBatisTestSupport.accountStore(db());
        store.save(account("acc_1", "a@example.com"));
        Instant consent = Instant.parse("2026-12-01T09:00:00Z");
        store.saveContact("acc_1", new EmergencyContact("小周", "13800001111", "室友"), consent);

        EmergencyContact contact = store.findContact("acc_1").orElseThrow();
        assertEquals("13800001111", contact.phone());
        assertEquals(consent, store.contactConsentAt("acc_1").orElseThrow());
        assertEquals("pbkdf2-sha256$1$x$y", store.findById("acc_1").orElseThrow().passwordHash());

        // 不传 consent = 撤回预授权；传空联系人 = 连号码一起清掉。
        store.saveContact("acc_1", contact);
        assertTrue(store.contactConsentAt("acc_1").isEmpty());
        store.saveContact("acc_1", EmergencyContact.EMPTY);
        assertTrue(store.findContact("acc_1").isEmpty(), "清空后应当视为没填过，而不是一条空记录");
        assertTrue(store.contactConsentAt("acc_1").isEmpty());
    }
}
