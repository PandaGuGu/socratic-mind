package com.socraticmind.agent.cbt.safety;

import com.socraticmind.session.CrisisCard;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 求助清单的配置边界。
 *
 * 这里锁两件事：分隔符认得全（运维不该因为用了顿号就没配上），
 * 以及"没配"必须退回结构性写法——不能因为配置为空就渲染出一张空卡片。
 */
class SafetyContactsTest {

    @Test
    void splitsOnCommonSeparators() {
        SafetyContacts c = new SafetyContacts("120 急救,110 报警、12356 心理援助热线；当地急诊");
        assertEquals(List.of("120 急救", "110 报警", "12356 心理援助热线", "当地急诊"), c.hotlines());
        assertTrue(c.configured());
    }

    @Test
    void splitsOnNewlinesToo() {
        SafetyContacts c = new SafetyContacts("120 急救\n12356 心理援助热线\n");
        assertEquals(2, c.hotlines().size());
    }

    @Test
    void blankFallsBackToStructuralWording() {
        SafetyContacts c = new SafetyContacts("   ");
        assertFalse(c.configured());
        assertEquals(CrisisCard.DEFAULT_HOTLINES, c.hotlines());
    }

    @Test
    void ignoresEmptySegments() {
        SafetyContacts c = new SafetyContacts(",,120 急救,,");
        assertEquals(List.of("120 急救"), c.hotlines());
    }
}
