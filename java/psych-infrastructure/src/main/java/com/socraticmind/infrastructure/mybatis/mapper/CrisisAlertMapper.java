package com.socraticmind.infrastructure.mybatis.mapper;

import com.socraticmind.infrastructure.mybatis.row.AlertDeliveryRow;
import com.socraticmind.infrastructure.mybatis.row.CrisisAlertRow;
import org.apache.ibatis.annotations.Param;

import java.time.Instant;
import java.util.List;

/** 告警与投递的 SQL 映射。 */
public interface CrisisAlertMapper {

    CrisisAlertRow findById(@Param("id") String id);

    CrisisAlertRow findBySessionAndKind(@Param("sessionId") String sessionId,
                                        @Param("kind") String kind);

    List<CrisisAlertRow> findRecent(@Param("limit") int limit);

    int insert(CrisisAlertRow row);

    int ack(@Param("id") String id, @Param("by") String by, @Param("at") Instant at);

    AlertDeliveryRow findDelivery(@Param("alertId") String alertId,
                                  @Param("channel") String channel,
                                  @Param("targetKey") String targetKey,
                                  @Param("trigger") String trigger);

    int insertDelivery(AlertDeliveryRow row);

    int updateDelivery(AlertDeliveryRow row);

    List<AlertDeliveryRow> findDeliveries(@Param("alertId") String alertId);
}
