package com.socraticmind.infrastructure.mybatis;

import org.apache.ibatis.type.BaseTypeHandler;
import org.apache.ibatis.type.JdbcType;

import java.sql.CallableStatement;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.SQLException;
import java.sql.Timestamp;
import java.time.Instant;

/**
 * Instant ↔ TIMESTAMP WITH TIME ZONE。
 *
 * 不直接用 MyBatis 自带的 InstantTypeHandler：它走 {@code setObject}，
 * 在 H2（PostgreSQL 兼容模式）上对 Instant 的接受度随版本变化，
 * 而本项目的测试与开发档都用 H2。显式转成 Timestamp 只有一种行为，
 * 也把"库里存的是 UTC 瞬间"这件事写在代码里。
 *
 * 读：{@code getTimestamp} 按 JVM 时区解释列值，但驱动返回的是同一瞬间，
 * {@code toInstant()} 与时区无关——这是安全的做法。
 */
public class InstantTypeHandler extends BaseTypeHandler<Instant> {

    @Override
    public void setNonNullParameter(PreparedStatement ps, int i, Instant value, JdbcType jdbcType)
            throws SQLException {
        ps.setTimestamp(i, Timestamp.from(value));
    }

    @Override
    public Instant getNullableResult(ResultSet rs, String column) throws SQLException {
        Timestamp ts = rs.getTimestamp(column);
        return ts == null ? null : ts.toInstant();
    }

    @Override
    public Instant getNullableResult(ResultSet rs, int columnIndex) throws SQLException {
        Timestamp ts = rs.getTimestamp(columnIndex);
        return ts == null ? null : ts.toInstant();
    }

    @Override
    public Instant getNullableResult(CallableStatement cs, int columnIndex) throws SQLException {
        Timestamp ts = cs.getTimestamp(columnIndex);
        return ts == null ? null : ts.toInstant();
    }
}
