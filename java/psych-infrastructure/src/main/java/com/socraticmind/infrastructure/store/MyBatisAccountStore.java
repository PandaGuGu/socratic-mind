package com.socraticmind.infrastructure.store;

import com.socraticmind.common.account.Account;
import com.socraticmind.common.account.EmergencyContact;
import com.socraticmind.common.port.AccountStore;
import com.socraticmind.infrastructure.mybatis.mapper.AccountMapper;
import com.socraticmind.infrastructure.mybatis.row.AccountRow;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.dao.DuplicateKeyException;
import org.springframework.stereotype.Component;

import java.time.Instant;
import java.util.List;
import java.util.Optional;

/**
 * 账号存储的 MyBatis 实现。
 *
 * 语义与 JDBC 版完全一致：
 * - 邮箱唯一靠数据库唯一索引，不靠"先查再插"；
 * - 唯一键冲突翻译成"这个邮箱已经注册过了"，交给接口层；
 * - updateSecurity 只碰安全字段，不顺手写回邮箱。
 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "true")
public class MyBatisAccountStore implements AccountStore {

    private final AccountMapper mapper;

    public MyBatisAccountStore(AccountMapper mapper) {
        this.mapper = mapper;
    }

    @Override
    public Optional<Account> findById(String id) {
        return Optional.ofNullable(mapper.findById(id)).map(MyBatisAccountStore::read);
    }

    @Override
    public Optional<Account> findByEmail(String email) {
        return Optional.ofNullable(mapper.findByEmail(email)).map(MyBatisAccountStore::read);
    }

    @Override
    public void save(Account account) {
        AccountRow row = new AccountRow();
        row.id = account.id();
        row.email = account.email();
        row.passwordHash = account.passwordHash();
        row.displayName = account.displayName();
        row.createdAt = account.createdAt();
        row.lastLoginAt = account.lastLoginAt();
        row.tokenEpoch = account.tokenEpoch();
        row.recoveryHash = account.recoveryHash();
        row.recoveryUsedAt = account.recoveryUsedAt();
        try {
            mapper.insert(row);
        } catch (DuplicateKeyException e) {
            throw new IllegalArgumentException("这个邮箱已经注册过了");
        }
    }

    @Override
    public void touchLogin(String id, Instant at) {
        mapper.touchLogin(id, at);
    }

    @Override
    public void updateSecurity(Account account) {
        AccountRow row = new AccountRow();
        row.id = account.id();
        row.passwordHash = account.passwordHash();
        row.tokenEpoch = account.tokenEpoch();
        row.recoveryHash = account.recoveryHash();
        row.recoveryUsedAt = account.recoveryUsedAt();
        mapper.updateSecurity(row);
    }

    @Override
    public Optional<EmergencyContact> findContact(String accountId) {
        return Optional.ofNullable(mapper.findById(accountId))
                .map(r -> new EmergencyContact(r.contactName, r.contactPhone, r.contactRelation))
                .filter(c -> !c.absent());
    }

    @Override
    public Optional<Instant> contactConsentAt(String accountId) {
        return Optional.ofNullable(mapper.findById(accountId))
                .map(r -> r.contactConsentAt);
    }

    @Override
    public void saveContact(String accountId, EmergencyContact contact, Instant consentAt) {
        EmergencyContact c = contact == null ? EmergencyContact.EMPTY : contact.sanitized();
        boolean absent = c.absent();
        mapper.updateContact(accountId, c.name(), c.phone(), c.relation(),
                absent ? null : consentAt);
    }

    @Override
    public List<Account> findAll() {
        return mapper.findAll().stream().map(MyBatisAccountStore::read).toList();
    }

    @Override
    public void delete(String id) {
        mapper.delete(id);
    }

    private static Account read(AccountRow r) {
        return new Account(r.id, r.email, r.passwordHash, r.displayName,
                r.createdAt, r.lastLoginAt, r.tokenEpoch, r.recoveryHash, r.recoveryUsedAt);
    }
}
