package com.kabusim.app

import com.kabusim.app.data.SessionStore
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ReleaseEndpointTest {
    @Test
    fun acceptsServeOriginAndNormalizesToApiRoot() {
        val origin = "https://example.tailnet.ts.net:10443"
        assertEquals("$origin/api/v1", SessionStore.normalizeBaseUrl(origin, allowHttp = false))
        assertEquals("$origin/api/v1", SessionStore.normalizeBaseUrl("$origin/api/v1/", allowHttp = false))
    }

    @Test
    fun refusesCleartextAndAmbiguousUrlsInRelease() {
        assertNull(SessionStore.normalizeBaseUrl("http://example.test", allowHttp = false))
        assertNull(SessionStore.normalizeBaseUrl("https://user@example.test", allowHttp = false))
        assertNull(SessionStore.normalizeBaseUrl("https://example.test/api/v1?a=b", allowHttp = false))
        assertNull(SessionStore.normalizeBaseUrl("https://example.test/wrong", allowHttp = false))
        assertEquals("http://10.0.2.2:8080/api/v1",
            SessionStore.normalizeBaseUrl("http://10.0.2.2:8080", allowHttp = true))
    }
}
