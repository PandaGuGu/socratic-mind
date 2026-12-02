package com.socraticmind.infrastructure.store;

import com.socraticmind.common.alert.AlertDelivery;
import com.socraticmind.common.alert.CrisisAlert;
import com.socraticmind.common.alert.CrisisAlertStore;
import com.socraticmind.infrastructure.mybatis.mapper.CrisisAlertMapper;
import com.socraticmind.infrastructure.mybatis.row.AlertDeliveryRow;
import com.socraticmind.infrastructure.mybatis.row.CrisisAlertRow;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.dao.DuplicateKeyException;
import org.springframework.stereotype.Component;

import java.time.Instant;
import java.util.List;
import java.util.Optional;

/**
 * 告警存储的 MyBatis 实现。
 *
 * saveIfAbsent 的两步（先查、撞键再回读）是刻意的：
 * 纯"先查后插"在并发下会给同一段会话建两条告警；
 * 纯"插入失败就抛"又会让第二个调用者拿不到已有那条、于是再发一次通知。
 * 唯一索引兜底 + 回读，两个问题一次解决。
 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "true")
public class MyBatisCrisisAlertStore implements CrisisAlertStore {

    private final CrisisAlertMapper mapper;

    public MyBatisCrisisAlertStore(CrisisAlertMapper mapper) {
        this.mapper = mapper;
    }

    @Override
    public CrisisAlert saveIfAbsent(CrisisAlert alert) {
        Optional<CrisisAlert> existing = findBySessionAndKind(alert.sessionId(), alert.kind());
        if (existing.isPresent()) return existing.get();
        try {
            mapper.insert(write(alert));
            return alert;
        } catch (DuplicateKeyException e) {
            return findBySessionAndKind(alert.sessionId(), alert.kind()).orElse(alert);
        }
    }

    @Override
    public Optional<CrisisAlert> findBySessionAndKind(String sessionId, String kind) {
        return Optional.ofNullable(mapper.findBySessionAndKind(sessionId, kind)).map(MyBatisCrisisAlertStore::read);
    }

    @Override
    public List<CrisisAlert> findRecent(int limit) {
        return mapper.findRecent(Math.max(1, Math.min(limit, 200))).stream()
                .map(MyBatisCrisisAlertStore::read).toList();
    }

    @Override
    public void ack(String alertId, String by, Instant at) {
        mapper.ack(alertId, by, at);
    }

    @Override
    public Optional<AlertDelivery> findDelivery(String alertId, String channel, String targetKey, String trigger) {
        return Optional.ofNullable(mapper.findDelivery(alertId, channel, targetKey, trigger))
                .map(MyBatisCrisisAlertStore::readDelivery);
    }

    @Override
    public boolean saveDelivery(AlertDelivery delivery) {
        try {
            mapper.insertDelivery(writeDelivery(delivery));
            return true;
        } catch (DuplicateKeyException e) {
            // 并发的两次 AUTO 投递：对方已经落了这一行，调用方应读回它而不是再发一次。
            return false;
        }
    }

    @Override
    public void updateDelivery(AlertDelivery delivery) {
        mapper.updateDelivery(writeDelivery(delivery));
    }

    @Override
    public List<AlertDelivery> findDeliveries(String alertId) {
        return mapper.findDeliveries(alertId).stream().map(MyBatisCrisisAlertStore::readDelivery).toList();
    }

    private static CrisisAlertRow write(CrisisAlert a) {
        CrisisAlertRow r = new CrisisAlertRow();
        r.id = a.id();
        r.sessionId = a.sessionId();
        r.userId = a.userId();
        r.accountId = a.accountId();
        r.kind = a.kind();
        r.rule = a.rule();
        r.reason = a.reason();
        r.status = a.status();
        r.ackedBy = a.ackedBy();
        r.ackedAt = a.ackedAt();
        r.createdAt = a.createdAt();
        return r;
    }

    private static CrisisAlert read(CrisisAlertRow r) {
        return new CrisisAlert(r.id, r.sessionId, r.userId, r.accountId, r.kind, r.rule, r.reason,
                r.status, r.ackedBy, r.ackedAt, r.createdAt);
    }

    private static AlertDeliveryRow writeDelivery(AlertDelivery d) {
        AlertDeliveryRow r = new AlertDeliveryRow();
        r.id = d.id();
        r.alertId = d.alertId();
        r.channel = d.channel();
        r.targetKey = d.targetKey();
        r.targetMasked = d.targetMasked();
        r.triggerKind = d.trigger();
        r.status = d.status();
        r.attempts = d.attempts();
        r.lastError = d.lastError();
        r.createdAt = d.createdAt();
        r.updatedAt = d.updatedAt();
        return r;
    }

    private static AlertDelivery readDelivery(AlertDeliveryRow r) {
        return new AlertDelivery(r.id, r.alertId, r.channel, r.targetKey, r.targetMasked,
                r.triggerKind, r.status, r.attempts, r.lastError, r.createdAt, r.updatedAt);
    }
}
