package com.socraticmind.app;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.ApplicationArguments;
import org.springframework.boot.ApplicationRunner;
import org.springframework.stereotype.Component;

/**
 * 启动时把"单实例前提"说出来（ADR-0011）。
 *
 * 这条约束写在文档里很久了，但它的失效方式是静默的：起第二个实例不会报错，
 * 只是限流各算各的、幂等表各存各的，于是"同一条消息被推进两轮"这类问题
 * 只在高并发或扩容当天出现，查起来毫无头绪。
 *
 * 做法不是拒绝启动（本地开发起两个实例是常事），而是在确实像"正式部署"的时候
 * 留一行 WARN，把代价写清楚。
 */
@Component
public class StartupGuard implements ApplicationRunner {

    private static final Logger log = LoggerFactory.getLogger(StartupGuard.class);

    private final String sessionStore;
    private final String rateLimitStore;
    private final String contextPath;

    public StartupGuard(@Value("${psych.session.store:memory}") String sessionStore,
                        @Value("${psych.rate-limit.store:memory}") String rateLimitStore,
                        @Value("${server.servlet.context-path:}") String contextPath) {
        this.sessionStore = sessionStore;
        this.rateLimitStore = rateLimitStore;
        this.contextPath = contextPath;
    }

    @Override
    public void run(ApplicationArguments args) {
        if (contextPath != null && !contextPath.isBlank() && !"/".equals(contextPath.trim())) {
            // 页面里的接口地址写的是 /api/...（根路径）。设了 context-path 之后，
            // 浏览器仍会打到 /api 而不是 <context>/api —— 所有请求 404，且页面本身打得开，
            // 看起来像"后端挂了"。部署到子路径需要先改前端，这里把话说在前面。
            log.warn("已设置 server.servlet.context-path={}：前台页面按根路径写接口地址，"
                    + "子路径部署需要先改前端（room/knowledge/account/share 的 API 常量）。", contextPath);
        }
        if (!"mybatis".equalsIgnoreCase(sessionStore) && !"jdbc".equalsIgnoreCase(sessionStore)) return;
        if ("jdbc".equalsIgnoreCase(rateLimitStore)) {
            log.info("会话与限流都已落库，但幂等表仍在进程内：扩容前要把它也挪出去（ADR-0011）。");
            return;
        }
        log.warn("限流计数在进程内、幂等表也在进程内：本进程只能单实例运行。"
                + "要起第二个副本，先把 psych.rate-limit.store 换成 jdbc，并替换 IdempotencyCache（ADR-0011）。");
    }
}
