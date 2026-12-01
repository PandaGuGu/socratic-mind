package com.socraticmind.agent.cbt.safety;

import com.socraticmind.session.CrisisCard;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

import java.util.ArrayList;
import java.util.List;

/**
 * 部署方配置的求助清单：急救、心理援助热线等。
 *
 * 为什么要有这个类，而不是继续只留 {@code CrisisCard.of(session, reason, contacts)}：
 * 那个重载存在了三个版本，却没有任何一处调用能传进自己的清单——配置只能靠改代码，
 * 等于"支持配置"这句话没有落地。真实危机里用户看到的始终是"你所在地区的急救电话"，
 * 而人在那一刻没法再去查号码。
 *
 * 取值来自 {@code psych.safety.hotlines}（env {@code PSYCH_HOTLINES}），
 * 用换行、英文逗号、顿号或分号分隔；留空则退回 {@link CrisisCard#DEFAULT_HOTLINES}
 * 的结构性写法——不写死某一地区的号码仍然是默认立场（docs/03-设计/02-安全与转介.md §4）。
 */
@Component
public class SafetyContacts {

    private final List<String> hotlines;

    @Autowired
    public SafetyContacts(@Value("${psych.safety.hotlines:}") String raw) {
        this.hotlines = parse(raw);
    }

    private SafetyContacts(List<String> hotlines) {
        this.hotlines = List.copyOf(hotlines);
    }

    /** 测试与脚本用：不配置任何号码，行为与历史一致。 */
    public static SafetyContacts empty() {
        return new SafetyContacts(List.of());
    }

    /** 至少一条；没配置时是结构性的"去当地查"。 */
    public List<String> hotlines() {
        return hotlines.isEmpty() ? CrisisCard.DEFAULT_HOTLINES : hotlines;
    }

    /** 是否配了具体号码：页面据此决定要不要渲染成可拨号的样子由前端自己判断，这里只说明来源。 */
    public boolean configured() {
        return !hotlines.isEmpty();
    }

    static List<String> parse(String raw) {
        if (raw == null || raw.isBlank()) return List.of();
        List<String> out = new ArrayList<>();
        for (String part : raw.split("[\\n,、;；]")) {
            String line = part.strip();
            if (!line.isEmpty()) out.add(line);
        }
        return List.copyOf(out);
    }
}
