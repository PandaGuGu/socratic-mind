package com.socraticmind.common.alert;

import java.time.Instant;
import java.util.List;
import java.util.Optional;

/**
 * 告警与投递的存储端口。
 *
 * {@link #saveIfAbsent} 返回"库里实际生效的那一条"，而不是 void：
 * 并发的两轮同时命中规则时，第二个调用者拿到的应该是第一个已经落库的告警，
 * 否则两边各发一次通知，值班的人会收到重复的两条。
 */
public interface CrisisAlertStore {

    CrisisAlert saveIfAbsent(CrisisAlert alert);

    Optional<CrisisAlert> findBySessionAndKind(String sessionId, String kind);

    List<CrisisAlert> findRecent(int limit);

    void ack(String alertId, String by, Instant at);

    Optional<AlertDelivery> findDelivery(String alertId, String channel, String targetKey, String trigger);

    /** 返回 false 表示同一 (alert, channel, target, trigger) 已存在：调用方不应再发一次。 */
    boolean saveDelivery(AlertDelivery delivery);

    void updateDelivery(AlertDelivery delivery);

    List<AlertDelivery> findDeliveries(String alertId);
}
