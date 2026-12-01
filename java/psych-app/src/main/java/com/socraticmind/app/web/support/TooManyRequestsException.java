package com.socraticmind.app.web.support;

/**
 * 触发限流：429。
 *
 * 带上 {@code Retry-After}：只回一句"太快了"而不说多久，客户端要么立刻重试（继续被拒），
 * 要么自己猜一个数。窗口长度调用方最清楚，所以由调用方给，默认 60 秒。
 */
public class TooManyRequestsException extends RuntimeException {

    private final int retryAfterSeconds;

    public TooManyRequestsException(String message) {
        this(message, 60);
    }

    public TooManyRequestsException(String message, int retryAfterSeconds) {
        super(message);
        this.retryAfterSeconds = Math.max(1, retryAfterSeconds);
    }

    public int retryAfterSeconds() {
        return retryAfterSeconds;
    }
}
