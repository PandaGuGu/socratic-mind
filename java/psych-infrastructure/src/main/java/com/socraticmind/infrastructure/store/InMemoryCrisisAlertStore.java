package com.socraticmind.infrastructure.store;

import com.socraticmind.common.alert.AlertDelivery;
import com.socraticmind.common.alert.CrisisAlert;
import com.socraticmind.common.alert.CrisisAlertStore;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.stereotype.Component;

import java.time.Instant;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

/**
 * 告警的内存实现：开发与测试用，重启即丢。
 *
 * 语义与 MyBatis 版对齐（尤其是 saveIfAbsent 返回已存在的那条），
 * 否则"内存档演示正常、落库档重复通知"这种差异只会在上线当天出现。
 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "false", matchIfMissing = true)
public class InMemoryCrisisAlertStore implements CrisisAlertStore {

    private final Map<String, CrisisAlert> alerts = new ConcurrentHashMap<>();
    private final Map<String, AlertDelivery> deliveries = new ConcurrentHashMap<>();

    @Override
    public CrisisAlert saveIfAbsent(CrisisAlert alert) {
        return alerts.computeIfAbsent(key(alert.sessionId(), alert.kind()), k -> alert);
    }

    @Override
    public Optional<CrisisAlert> findBySessionAndKind(String sessionId, String kind) {
        return Optional.ofNullable(alerts.get(key(sessionId, kind)));
    }

    @Override
    public List<CrisisAlert> findRecent(int limit) {
        return alerts.values().stream()
                .sorted(Comparator.comparing(CrisisAlert::createdAt).reversed())
                .limit(Math.max(1, Math.min(limit, 200)))
                .toList();
    }

    @Override
    public void ack(String alertId, String by, Instant at) {
        alerts.values().stream()
                .filter(a -> a.id().equals(alertId))
                .findFirst()
                .ifPresent(a -> alerts.put(key(a.sessionId(), a.kind()), a.acked(by, at)));
    }

    @Override
    public Optional<AlertDelivery> findDelivery(String alertId, String channel, String targetKey, String trigger) {
        return Optional.ofNullable(deliveries.get(deliveryKey(alertId, channel, targetKey, trigger)));
    }

    @Override
    public boolean saveDelivery(AlertDelivery delivery) {
        return deliveries.putIfAbsent(deliveryKey(delivery.alertId(), delivery.channel(),
                delivery.targetKey(), delivery.trigger()), delivery) == null;
    }

    @Override
    public void updateDelivery(AlertDelivery delivery) {
        deliveries.put(deliveryKey(delivery.alertId(), delivery.channel(),
                delivery.targetKey(), delivery.trigger()), delivery);
    }

    @Override
    public List<AlertDelivery> findDeliveries(String alertId) {
        return deliveries.values().stream()
                .filter(d -> d.alertId().equals(alertId))
                .sorted(Comparator.comparing(AlertDelivery::updatedAt).reversed())
                .toList();
    }

    private static String key(String sessionId, String kind) {
        return sessionId + "|" + kind;
    }

    private static String deliveryKey(String alertId, String channel, String targetKey, String trigger) {
        return alertId + "|" + channel + "|" + targetKey + "|" + trigger;
    }
}
