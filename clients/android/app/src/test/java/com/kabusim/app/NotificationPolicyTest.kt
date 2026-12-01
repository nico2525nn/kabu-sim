package com.kabusim.app

import com.kabusim.app.data.NotificationPolicy
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NotificationPolicyTest {
    @Test fun asyncTradeAndAlertOutcomesAreDeliverable() {
        assertTrue(NotificationPolicy.shouldDeliver("EXECUTION"))
        assertTrue(NotificationPolicy.shouldDeliver("ORDER_EXPIRED"))
        assertTrue(NotificationPolicy.shouldDeliver("PRICE_ALERT"))
        assertTrue(NotificationPolicy.shouldDeliver("MARGIN_CALL"))
    }

    @Test fun marketOpenAndCloseAreNeverDelivered() {
        assertFalse(NotificationPolicy.shouldDeliver("MARKET_OPEN"))
        assertFalse(NotificationPolicy.shouldDeliver("MARKET_CLOSE"))
        assertFalse(NotificationPolicy.shouldDeliver("UNKNOWN"))
    }
}
