package com.socraticmind.app.web.support;

import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletRequestWrapper;
import jakarta.servlet.http.HttpServletResponse;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.core.Ordered;
import org.springframework.core.annotation.Order;
import org.springframework.stereotype.Component;
import org.springframework.web.filter.OncePerRequestFilter;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;

/**
 * 只有**真的在自己前面**的反向代理，才有资格改写客户端地址。
 *
 * 之前的写法是：只要请求带了 {@code X-Forwarded-For} 就取第一段。这个头是客户端可以随便写的，
 * 于是限流键（按 IP）可以被一行 header 换掉——公开问答接口唯一的闸门等于没有。
 *
 * 现在的规则：
 * <ol>
 *   <li>直连对端（{@code getRemoteAddr()}）不在 {@code psych.web.trusted-proxies} 里 → 一律用它，
 *       完全不看 {@code X-Forwarded-For}；</li>
 *   <li>在里 → 从右往左走这条链，跳过受信任的跳数，遇到的第一个不可信地址才是客户端
 *       （最左边那段是客户端自己写的，不能信）。</li>
 * </ol>
 *
 * 改写方式是把请求包一层、让 {@code getRemoteAddr()} 返回算出来的地址，
 * 而不是在控制器里各自读头：读头这件事只解释一次，六个控制器就不会各写一版。
 *
 * 配置留空（默认）= 不信任任何代理。部署在 nginx / 云负载均衡后面时，
 * 必须把那一层的地址填进去，否则所有人都算成代理的 IP，按 IP 限流会变成"全站共享一份配额"。
 */
@Component
@Order(Ordered.HIGHEST_PRECEDENCE + 10)
public class ClientIpFilter extends OncePerRequestFilter {

    private static final Logger log = LoggerFactory.getLogger(ClientIpFilter.class);

    private final List<Cidr> trusted;

    public ClientIpFilter(@Value("${psych.web.trusted-proxies:}") String raw) {
        this.trusted = parse(raw);
        if (!trusted.isEmpty()) {
            log.info("受信任的反向代理：{} 个地址段（X-Forwarded-For 只在这些对端后面才被采信）", trusted.size());
        }
    }

    boolean trusts(String ip) {
        if (ip == null) return false;
        for (Cidr cidr : trusted) {
            if (cidr.contains(ip)) return true;
        }
        return false;
    }

    @Override
    protected void doFilterInternal(HttpServletRequest request, HttpServletResponse response,
                                    FilterChain chain) throws ServletException, IOException {
        String peer = request.getRemoteAddr();
        String forwarded = request.getHeader("X-Forwarded-For");
        if (trusted.isEmpty() || forwarded == null || forwarded.isBlank() || !trusts(peer)) {
            chain.doFilter(request, response);
            return;
        }

        String client = peer;
        String[] hops = forwarded.split(",");
        for (int i = hops.length - 1; i >= 0; i--) {
            String hop = hops[i].trim();
            if (hop.isEmpty()) continue;
            // 从右往左第一个"不可信"的跳，才是真正发起请求的那一端。
            if (!trusts(hop)) {
                client = hop;
                break;
            }
        }
        chain.doFilter(new RemoteAddrRequest(request, client), response);
    }

    /** 只改 getRemoteAddr()：其它一切都要原样传给下游。 */
    private static final class RemoteAddrRequest extends HttpServletRequestWrapper {
        private final String remoteAddr;

        RemoteAddrRequest(HttpServletRequest request, String remoteAddr) {
            super(request);
            this.remoteAddr = remoteAddr;
        }

        @Override
        public String getRemoteAddr() {
            return remoteAddr;
        }
    }

    /** 支持单个 IPv4/IPv6 地址与 IPv4 CIDR（{@code 172.17.0.0/16}）；IPv6 只支持精确匹配。 */
    record Cidr(long network, int bits, String exact) {

        boolean contains(String ip) {
            if (ip == null || ip.isBlank()) return false;
            if (exact != null) return exact.equalsIgnoreCase(ip.trim());
            long value = ipv4(ip.trim());
            if (value < 0) return false;
            long mask = bits == 0 ? 0 : (0xFFFFFFFFL << (32 - bits)) & 0xFFFFFFFFL;
            return (value & mask) == (network & mask);
        }

        private static long ipv4(String ip) {
            String[] parts = ip.split("\\.");
            if (parts.length != 4) return -1;
            long out = 0;
            for (String part : parts) {
                int octet;
                try {
                    octet = Integer.parseInt(part);
                } catch (NumberFormatException e) {
                    return -1;
                }
                if (octet < 0 || octet > 255) return -1;
                out = (out << 8) | octet;
            }
            return out;
        }
    }

    static List<Cidr> parse(String raw) {
        List<Cidr> out = new ArrayList<>();
        if (raw == null || raw.isBlank()) return out;
        for (String token : raw.split("[,;\\s]+")) {
            String item = token.trim();
            if (item.isEmpty()) continue;
            int slash = item.indexOf('/');
            if (slash < 0) {
                long v = Cidr.ipv4(item);
                if (v >= 0) {
                    out.add(new Cidr(v, 32, null));
                } else if (item.indexOf(':') >= 0) {
                    // IPv6 只做精确匹配：写成什么就要配成什么（本项目默认按 IPv4 部署）。
                    out.add(new Cidr(0, 0, item));
                } else {
                    log.warn("忽略无法解析的代理地址：{}", item);
                }
                continue;
            }
            long v = Cidr.ipv4(item.substring(0, slash));
            int bits;
            try {
                bits = Integer.parseInt(item.substring(slash + 1));
            } catch (NumberFormatException e) {
                log.warn("忽略无法解析的代理地址段：{}", item);
                continue;
            }
            if (v < 0 || bits < 0 || bits > 32) {
                log.warn("忽略无法解析的代理地址段：{}", item);
                continue;
            }
            out.add(new Cidr(v, bits, null));
        }
        return out;
    }
}
