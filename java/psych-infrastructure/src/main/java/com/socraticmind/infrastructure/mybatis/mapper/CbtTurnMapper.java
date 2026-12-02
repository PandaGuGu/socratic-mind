package com.socraticmind.infrastructure.mybatis.mapper;

import com.socraticmind.infrastructure.mybatis.row.CbtTurnRow;
import org.apache.ibatis.annotations.Param;

import java.util.List;

/** 轮次轨迹表：只增不读回业务判断，读出来给审计与评测。 */
public interface CbtTurnMapper {

    int deleteBySession(@Param("sessionId") String sessionId);

    int insertBatch(@Param("rows") List<CbtTurnRow> rows);

    List<CbtTurnRow> findBySession(@Param("sessionId") String sessionId);
}
