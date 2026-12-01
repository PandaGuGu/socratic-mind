package com.socraticmind.app.web.support;

import org.junit.jupiter.api.Test;
import org.springframework.mock.web.MockHttpServletRequest;
import org.springframework.mock.web.MockHttpServletResponse;

import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 只有"真的在自己前面"的代理才能改写客户端地址。
 *
 * 这一组的价值在于堵住一个很便宜的攻击：限流键按 IP 算，
 * 而 X-Forwarded-For 是客户端随手就能写的。信它，等于把闸门交给来访者自己。
 */
class ClientIpFilterTest {

    private static String resolve(ClientIpFilter filter, String peer, String forwarded) throws Exception {
        MockHttpServletRequest request = new MockHttpServletRequest("GET", "/api/cbt/sessions");
        request.setRemoteAddr(peer);
        if (forwarded != null) request.addHeader("X-Forwarded-For", forwarded);
        AtomicReference<String> seen = new AtomicReference<>();
        filter.doFilter(request, new MockHttpServletResponse(),
                (req, res) -> seen.set(req.getRemoteAddr()));
        return seen.get();
    }

    @Test
    void spoofedForwardedForIsIgnoredWhenNoProxyIsConfigured() throws Exception {
        ClientIpFilter filter = new ClientIpFilter("");
        assertEquals("203.0.113.7", resolve(filter, "203.0.113.7", "1.2.3.4"),
                "没配置代理时，直连对端就是答案，头里的内容一律不看");
    }

    @Test
    void forwardedForIsHonouredOnlyFromATrustedPeer() throws Exception {
        ClientIpFilter filter = new ClientIpFilter("10.0.0.5");
        assertEquals("198.51.100.9", resolve(filter, "10.0.0.5", "198.51.100.9"),
                "受信任代理转发的地址才被采信");
        assertEquals("203.0.113.7", resolve(filter, "203.0.113.7", "198.51.100.9"),
                "对端不可信时，头里的伪造值必须被丢掉");
    }

    @Test
    void walksFromTheRightAndSkipsTrustedHops() throws Exception {
        // 客户端自己塞了最左边那段；真正的来源是右边第一个不可信的跳。
        ClientIpFilter filter = new ClientIpFilter("10.0.0.0/8");
        assertEquals("198.51.100.9",
                resolve(filter, "10.0.0.5", "1.2.3.4, 198.51.100.9, 10.1.2.3"));
    }

    @Test
    void cidrAndExactAddressesBothWork() {
        ClientIpFilter filter = new ClientIpFilter("172.16.0.0/12, 127.0.0.1, ::1");
        assertTrue(filter.trusts("172.17.0.2"));
        assertTrue(filter.trusts("172.31.255.254"));
        assertFalse(filter.trusts("172.32.0.1"), "172.32 已经在 /12 之外");
        assertTrue(filter.trusts("127.0.0.1"));
        assertTrue(filter.trusts("::1"));
        assertFalse(filter.trusts("8.8.8.8"));
    }

    @Test
    void blankAndGarbageEntriesAreDropped() {
        assertTrue(ClientIpFilter.parse(null).isEmpty());
        assertTrue(ClientIpFilter.parse("  ").isEmpty());
        assertEquals(1, ClientIpFilter.parse("not-an-ip,172.16.0.0/12").size(),
                "一条坏配置不该让整个列表失效，但它自己也不该被当成有效地址段");
    }
}
