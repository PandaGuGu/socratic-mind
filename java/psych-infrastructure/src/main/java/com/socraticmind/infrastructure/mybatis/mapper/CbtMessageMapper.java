package com.socraticmind.infrastructure.mybatis.mapper;

import com.socraticmind.infrastructure.mybatis.row.CbtMessageRow;
import org.apache.ibatis.annotations.Param;

import java.util.List;

/** 消息表：整轮覆盖写（先删后批量插），读时按 seq 还原顺序。 */
public interface CbtMessageMapper {

    int deleteBySession(@Param("sessionId") String sessionId);

    int insertBatch(@Param("rows") List<CbtMessageRow> rows);

    List<CbtMessageRow> findBySession(@Param("sessionId") String sessionId);
}
