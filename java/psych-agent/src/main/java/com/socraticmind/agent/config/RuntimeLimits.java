package com.socraticmind.agent.config;

/**
 * 运行参数：限流与长度这类"要能在线调"的数值。
 *
 * 为什么单独一份：它们跟策略、流程、安全规则一样，都是运维会在半夜改的东西
 * （比如上游模型变慢要降频、有人刷接口要收紧），不该为了改一个数字重新打包。
 *
 * 覆盖范围是**所有对外入口的频率闸门**，不只是消息数：以前只有"每分钟消息数"和
 * "每小时开新会话"两项能调，其余七八个（注册、登录、导出、门外、转写、公开问答）
 * 写死在控制器里，于是"限流都能改"只对一半是真的。文档承诺什么，这里就得有什么。
 *
 * 仍然不可调的：管理员登录（它是配置入口本身，不能由被配置的对象放宽）、
 * 幂等表容量（内存上限，不是业务策略）。
 */
public record RuntimeLimits(
        int version,
        String updatedAt,
        String updatedBy,
        int maxMessageChars,
        int messagesPerMinute,
        int newSessionsPerHour,
        int registerPerHour,
        int loginPerMinute,
        int exportPerMinute,
        int freePerMinute,
        int asrPerMinute,
        int knowledgePerMinute
) {

    public static RuntimeLimits defaults() {
        return new RuntimeLimits(1, null, "system",
                2000,
                60,   // 每用户每分钟消息数（房间里）
                30,   // 每 IP 每小时开新会话
                20,   // 每 IP 每小时注册
                60,   // 每 IP 每分钟登录尝试
                5,    // 每用户每分钟导出
                30,   // 每用户每分钟门外发言
                20,   // 每 IP 每分钟语音转写
                20);  // 每 IP 每分钟公开问答
    }

    /**
     * 旧配置文件兼容：缺字段读出来是 0，直接生效会把所有入口一次关死。
     *
     * 0 在这几个位置上没有任何合法含义（"0 条/分钟"就是全拦），所以一律按"没配置"处理，
     * 补成默认值。版本号也补，免得旧文件的 v0 覆盖掉历史。
     */
    public RuntimeLimits orDefaults() {
        RuntimeLimits d = defaults();
        return new RuntimeLimits(
                version > 0 ? version : d.version,
                updatedAt,
                updatedBy == null || updatedBy.isBlank() ? d.updatedBy : updatedBy,
                maxMessageChars > 0 ? maxMessageChars : d.maxMessageChars,
                messagesPerMinute > 0 ? messagesPerMinute : d.messagesPerMinute,
                newSessionsPerHour > 0 ? newSessionsPerHour : d.newSessionsPerHour,
                registerPerHour > 0 ? registerPerHour : d.registerPerHour,
                loginPerMinute > 0 ? loginPerMinute : d.loginPerMinute,
                exportPerMinute > 0 ? exportPerMinute : d.exportPerMinute,
                freePerMinute > 0 ? freePerMinute : d.freePerMinute,
                asrPerMinute > 0 ? asrPerMinute : d.asrPerMinute,
                knowledgePerMinute > 0 ? knowledgePerMinute : d.knowledgePerMinute);
    }

    /**
     * 是否缺字段（用来提示"这份文件是旧版，保存一次会写回完整格式"）。
     *
     * 必须 {@code @JsonIgnore}：Jackson 会把 {@code isXxx()} 当成一个属性写进 JSON，
     * 于是快照里多出 "incomplete": false，而回滚读回来时又不认这个字段——
     * 一次保存就让历史版本读不出来。派生方法不是数据，不该进序列化。
     */
    @com.fasterxml.jackson.annotation.JsonIgnore
    public boolean isIncomplete() {
        return registerPerHour <= 0 || loginPerMinute <= 0 || exportPerMinute <= 0
                || freePerMinute <= 0 || asrPerMinute <= 0 || knowledgePerMinute <= 0;
    }
}
