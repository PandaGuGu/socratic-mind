package com.socraticmind.infrastructure.mybatis.mapper;

import com.socraticmind.infrastructure.mybatis.row.AccountRow;
import org.apache.ibatis.annotations.Param;

import java.time.Instant;
import java.util.List;

/**
 * 账号表。
 *
 * 唯一索引冲突由数据库抛 DuplicateKeyException，适配器再翻译成人话；
 * 不在 SQL 里写 "ON CONFLICT DO NOTHING"——那样"重复注册"会静默成功。
 */
public interface AccountMapper {

    AccountRow findById(@Param("id") String id);

    AccountRow findByEmail(@Param("email") String email);

    int insert(AccountRow row);

    int touchLogin(@Param("id") String id, @Param("at") Instant at);

    int updateSecurity(AccountRow row);

    int updateContact(@Param("accountId") String accountId,
                      @Param("name") String name,
                      @Param("phone") String phone,
                      @Param("relation") String relation,
                      @Param("consentAt") Instant consentAt);

    List<AccountRow> findAll();

    int delete(@Param("id") String id);
}
