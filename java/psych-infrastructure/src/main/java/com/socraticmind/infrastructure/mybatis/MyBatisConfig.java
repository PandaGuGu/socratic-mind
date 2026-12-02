package com.socraticmind.infrastructure.mybatis;

import org.apache.ibatis.session.SqlSessionFactory;
import org.mybatis.spring.SqlSessionFactoryBean;
import org.mybatis.spring.SqlSessionTemplate;
import org.mybatis.spring.annotation.MapperScan;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
import org.springframework.core.io.support.PathMatchingResourcePatternResolver;

import javax.sql.DataSource;
import java.time.Instant;

/**
 * MyBatis 的装配（SSM 里的 M）。
 *
 * 三件事，对应传统 SSM 的 applicationContext.xml：
 * 1. SqlSessionFactory —— 数据源、Mapper XML、下划线转驼峰、Instant 处理器；
 * 2. @MapperScan —— 把 mapper 接口注册成 Spring Bean，业务层只认接口；
 * 3. SqlSessionTemplate —— 线程安全，绑定 Spring 事务（Mapper 调用会加入外层事务）。
 *
 * 为什么手写而不是引 mybatis-spring-boot-starter：
 * 数据源由 {@link com.socraticmind.infrastructure.store.PostgresConfig} 按
 * {@code psych.db.enabled} 决定是否装配（内存档没有数据库）。starter 的自动配置
 * 会抢在条件之前要求一个 DataSource，反而要再加 exclude 关掉。这里只写需要的三行。
 */
@Configuration
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "true")
@MapperScan("com.socraticmind.infrastructure.mybatis.mapper")
public class MyBatisConfig {

    @Bean
    public SqlSessionFactory sqlSessionFactory(DataSource dataSource) throws Exception {
        SqlSessionFactoryBean factory = new SqlSessionFactoryBean();
        factory.setDataSource(dataSource);
        factory.setMapperLocations(new PathMatchingResourcePatternResolver()
                .getResources("classpath:mapper/*.xml"));

        org.apache.ibatis.session.Configuration config = new org.apache.ibatis.session.Configuration();
        // session_id -> sessionId。没有这一行，每张表都要写满 <resultMap>。
        config.setMapUnderscoreToCamelCase(true);
        // 缓存默认关闭：会话状态由应用层显式 save，读缓存会让"刚确认完刷新还是旧的"。
        config.setCacheEnabled(false);
        config.getTypeHandlerRegistry().register(Instant.class, new InstantTypeHandler());
        factory.setConfiguration(config);
        return factory.getObject();
    }

    @Bean
    public SqlSessionTemplate sqlSessionTemplate(SqlSessionFactory sqlSessionFactory) {
        return new SqlSessionTemplate(sqlSessionFactory);
    }
}
