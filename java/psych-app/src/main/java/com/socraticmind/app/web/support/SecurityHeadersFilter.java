package com.socraticmind.app.web.support;

import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import org.springframework.core.Ordered;
import org.springframework.core.annotation.Order;
import org.springframework.stereotype.Component;
import org.springframework.web.filter.OncePerRequestFilter;

import java.io.IOException;

/**
 * 应用自己带的几个安全响应头。
 *
 * 边缘档（Caddy）已经设过一遍，为什么这里还要：应用端口 8099 仍然发布着，
 * 本机、内网、容器排查时大家是直连它的；只靠"记得走代理"来保证这几个头，
 * 等于把安全前提写在文档里而不是代码里。
 *
 * 逐条说明：
 * <ul>
 *   <li>{@code frame-ancestors 'self'} / {@code X-Frame-Options: SAMEORIGIN}：
 *       不许别的站点把我们嵌进 iframe 伪装成"心理咨询"。一个处理自伤内容的页面被套壳，
 *       是可以直接骗到人的。</li>
 *   <li>{@code Referrer-Policy: no-referrer}：一次性分享链接把令牌放在查询串里，
 *       默认的 referrer 会把它带到下一个站点。</li>
 *   <li>{@code nosniff}：不按内容猜类型。</li>
 *   <li>CSP：只允许同源资源；内联样式/脚本暂时放行（房间页目前是单文件），
 *       其余一律拒绝——先把"能执行外部脚本"这条路关掉，比留空更接近目标。</li>
 *   <li>{@code Permissions-Policy}：麦克风只给自己（语音输入要用），其余全关。</li>
 *   <li>HSTS 只在请求确实走 HTTPS 时加：本地 http 下加 HSTS 会让浏览器此后强制跳 https。</li>
 * </ul>
 */
@Component
@Order(Ordered.HIGHEST_PRECEDENCE + 20)
public class SecurityHeadersFilter extends OncePerRequestFilter {

    private static final String CSP = String.join("; ",
            "default-src 'self'",
            "base-uri 'self'",
            "object-src 'none'",
            "frame-ancestors 'self'",
            "img-src 'self' data: blob:",
            "style-src 'self' 'unsafe-inline'",
            "script-src 'self' 'unsafe-inline'",
            "connect-src 'self'",
            "media-src 'self' blob:",
            "form-action 'self'");

    @Override
    protected void doFilterInternal(HttpServletRequest request, HttpServletResponse response,
                                    FilterChain chain) throws ServletException, IOException {
        response.setHeader("X-Content-Type-Options", "nosniff");
        response.setHeader("X-Frame-Options", "SAMEORIGIN");
        response.setHeader("Referrer-Policy", "no-referrer");
        response.setHeader("Content-Security-Policy", CSP);
        response.setHeader("Permissions-Policy", "camera=(), geolocation=(), microphone=(self)");
        if (request.isSecure()) {
            response.setHeader("Strict-Transport-Security", "max-age=31536000; includeSubDomains");
        }
        chain.doFilter(request, response);
    }
}
