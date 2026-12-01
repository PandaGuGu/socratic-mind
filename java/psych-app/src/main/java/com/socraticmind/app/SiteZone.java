package com.socraticmind.app;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

import java.time.ZoneId;
import java.util.TimeZone;

/**
 * 站点时区：一个开关，管住所有"按天"的东西。
 *
 * 情绪按天聚合（`MoodTrend`）、危机卡上的时间、导出文件名，原先都用
 * {@code ZoneId.systemDefault()} —— 也就是"宿主机碰巧是什么时区就是什么"。
 * 容器里靠 `TZ=Asia/Shanghai` 兜住，`java -jar` 则跟随操作系统；
 * 一旦容器忘了设 TZ（默认 UTC），"今天"就从早上 8 点开始算，而且没有任何报错。
 *
 * 这里把 JVM 默认时区设成 `psych.zone-id`；留空时不动，仍走 TZ / 系统时区。
 * 用设置默认时区而不是给每处传参，是因为"按天"的边界必须**全站一致**：
 * 有的地方用配置、有的地方用系统，比统一用系统更难查。
 */
@Component
public class SiteZone {

    private static final Logger log = LoggerFactory.getLogger(SiteZone.class);

    public SiteZone(@Value("${psych.zone-id:}") String zoneId) {
        if (zoneId == null || zoneId.isBlank()) {
            log.info("未配置 psych.zone-id，按系统时区（{}）计算\"按天\"的边界", ZoneId.systemDefault());
            return;
        }
        ZoneId zone;
        try {
            zone = ZoneId.of(zoneId.trim());
        } catch (RuntimeException e) {
            // 配置写错不该让服务起不来，但必须喊出来：日子算错比启动失败更难发现。
            log.error("psych.zone-id 不是合法时区（{}），继续使用系统时区 {}", zoneId, ZoneId.systemDefault());
            return;
        }
        TimeZone.setDefault(TimeZone.getTimeZone(zone));
        log.info("站点时区：{}（情绪按天聚合、危机卡时间、导出文件名都按它算）", zone);
    }
}
