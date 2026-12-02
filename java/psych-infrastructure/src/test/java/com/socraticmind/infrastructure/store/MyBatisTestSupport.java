package com.socraticmind.infrastructure.store;

import com.socraticmind.infrastructure.mybatis.MyBatisConfig;
import com.socraticmind.infrastructure.mybatis.mapper.AccountMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CbtMessageMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CbtSessionMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CbtTurnMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CrisisAlertMapper;
import org.apache.ibatis.session.SqlSessionFactory;
import org.mybatis.spring.SqlSessionTemplate;
import org.springframework.core.io.ClassPathResource;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.datasource.DriverManagerDataSource;
import org.springframework.jdbc.datasource.init.ResourceDatabasePopulator;

import javax.sql.DataSource;

/**
 * 测试用装配：H2（PostgreSQL 兼容模式）+ 与生产完全相同的 MyBatis 配置。
 *
 * 用 {@link MyBatisConfig#sqlSessionFactory} 而不是在测试里另写一份：
 * 测试与生产的差异只能来自"用哪个库"，不能来自"有两套 MyBatis 配置"。
 * 每张测试表都在独立的 H2 内存库里建，互不干扰。
 */
final class MyBatisTestSupport {

    private MyBatisTestSupport() {
    }

    static DataSource dataSource(String name) {
        DriverManagerDataSource ds = new DriverManagerDataSource(
                "jdbc:h2:mem:" + name + System.nanoTime()
                        + ";MODE=PostgreSQL;DATABASE_TO_LOWER=TRUE;DB_CLOSE_DELAY=-1",
                "sa", "");
        ds.setDriverClassName("org.h2.Driver");
        new ResourceDatabasePopulator(new ClassPathResource("db/schema-cbt.sql")).execute(ds);
        return ds;
    }

    static SqlSessionFactory factory(DataSource ds) {
        try {
            return new MyBatisConfig().sqlSessionFactory(ds);
        } catch (Exception e) {
            throw new IllegalStateException("测试用 SqlSessionFactory 装配失败", e);
        }
    }

    static SqlSessionTemplate session(DataSource ds) {
        return new SqlSessionTemplate(factory(ds));
    }

    static MyBatisCbtSessionStore sessionStore(DataSource ds) {
        SqlSessionTemplate t = session(ds);
        return new MyBatisCbtSessionStore(t.getMapper(CbtSessionMapper.class),
                t.getMapper(CbtMessageMapper.class), t.getMapper(CbtTurnMapper.class));
    }

    static MyBatisAccountStore accountStore(DataSource ds) {
        return new MyBatisAccountStore(session(ds).getMapper(AccountMapper.class));
    }

    static MyBatisCrisisAlertStore alertStore(DataSource ds) {
        return new MyBatisCrisisAlertStore(session(ds).getMapper(CrisisAlertMapper.class));
    }

    static JdbcTemplate jdbc(DataSource ds) {
        return new JdbcTemplate(ds);
    }
}
