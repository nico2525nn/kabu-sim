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
}
