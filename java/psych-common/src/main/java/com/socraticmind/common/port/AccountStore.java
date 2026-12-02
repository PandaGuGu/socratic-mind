package com.socraticmind.common.port;

import com.socraticmind.common.account.Account;
import com.socraticmind.common.account.EmergencyContact;

import java.time.Instant;
import java.util.List;
import java.util.Optional;

/**
 * 账号存储端口。与 {@code CbtSessionStore} 同样的理由：换库只换实现。
 *
 * 约定：email 由调用方（AuthService）统一转小写后再传入，存储层不再做归一化，
 * 避免"内存实现转了、JDBC 实现忘了"这类只在某一种配置下出现的重复注册。
 */
public interface AccountStore {

    Optional<Account> findById(String id);

    Optional<Account> findByEmail(String email);

    /** 邮箱冲突由存储层的唯一约束兜底，应用层先查一次只是为了给出人话错误。 */
    void save(Account account);

    void touchLogin(String id, Instant at);

    /**
     * 只更新安全相关字段：口令摘要、令牌代数、恢复码摘要与使用时间。
     * 单独一个方法而不是整行 update，是为了避免"顺手把邮箱写回去"这类越权改写。
     */
    void updateSecurity(Account account);

    /** 运营视图用：只读列表，按创建时间倒序。不做分页——账号数不是这个量级的瓶颈。 */
    List<Account> findAll();

    /**
     * 账号上保存的紧急联系人。为空表示没填过。
     * 单独读写而不是塞进 {@link Account}：它会变，而且不属于"证明你是你"的那部分。
     */
    Optional<EmergencyContact> findContact(String accountId);

    /**
     * 账号上的预授权时间：用户在账号页明确勾过"危机时可以用这个号码通知他"。
     *
     * 它只在开新会话时被复制到会话，之后以会话上的授权为准。
     * 账号上改号码即清空——旧同意不能再指向一个新的号码。
     */
    Optional<Instant> contactConsentAt(String accountId);

    void saveContact(String accountId, EmergencyContact contact, Instant consentAt);

    /** 不带授权的保存：等价于撤回预授权。 */
    default void saveContact(String accountId, EmergencyContact contact) {
        saveContact(accountId, contact, null);
    }

    /**
     * 注销：删除账号本身。会话不跟着删——它们的第一归属是设备（ADR-0009），
     * 调用方需要先解除认领（{@code CbtSessionStore.releaseAccount}），再删账号。
     */
    void delete(String id);
}
