package com.socraticmind.infrastructure.mybatis.mapper;

import com.socraticmind.infrastructure.mybatis.row.CbtSessionRow;
import org.apache.ibatis.annotations.Param;

import java.time.Instant;
import java.util.List;

/**
 * 会话主表的 SQL 映射。语句在 {@code mapper/CbtSessionMapper.xml}。
 *
 * 分页查询把"账号 / 设备二选一"写成 XML 里的 choose，而不是在 Java 里拼列名：
 * 列名来自外部输入时，字符串拼接就是把注入面重新打开一次。
 */
public interface CbtSessionMapper {

    int update(CbtSessionRow row);

    int insert(CbtSessionRow row);

    CbtSessionRow findById(@Param("id") String id);

    List<String> findIdsByUser(@Param("userId") String userId);

    List<String> findIdsVisible(@Param("userId") String userId,
                                @Param("accountId") String accountId);

    List<String> findIdsVisiblePage(@Param("userId") String userId,
                                    @Param("accountId") String accountId,
                                    @Param("beforeAt") Instant beforeAt,
                                    @Param("beforeId") String beforeId,
                                    @Param("limit") int limit);

    List<String> findIdsVisibleCbt(@Param("userId") String userId,
                                   @Param("accountId") String accountId);

    List<String> findIdsVisibleCbtPage(@Param("userId") String userId,
                                       @Param("accountId") String accountId,
                                       @Param("beforeAt") Instant beforeAt,
                                       @Param("beforeId") String beforeId,
                                       @Param("limit") int limit);

    int countClaimable(@Param("userId") String userId);

    int claim(@Param("userId") String userId, @Param("accountId") String accountId);

    int releaseAccount(@Param("accountId") String accountId);
}
