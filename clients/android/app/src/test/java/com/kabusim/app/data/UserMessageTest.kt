package com.kabusim.app.data

import org.junit.Assert.assertEquals
import org.junit.Test

class UserMessageTest {
    @Test fun keepsJapaneseServerMessages() {
        assertEquals("返済可能な建玉が不足しています", userMessage(409, "返済可能な建玉が不足しています"))
    }

    @Test fun replacesRawEnglishMessages() {
        assertEquals("見つかりません。サーバーが古い場合は更新してください", userMessage(404, "not found"))
        assertEquals("入力内容を確認してください", userMessage(400, "invalid product"))
    }

    @Test fun nonJsonErrorBodiesFallBackToStatus() {
        // A reverse proxy's HTML 502 page has no message to keep.
        assertEquals("サーバーで問題が発生しました。しばらくしてからやり直してください", userMessage(502, ""))
        assertEquals("操作が多すぎます。少し待ってからやり直してください", userMessage(429, ""))
    }
}
