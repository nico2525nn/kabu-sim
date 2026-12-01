package com.kabusim.app

import com.google.gson.Gson
import com.kabusim.app.data.OrderData
import org.junit.Assert.*
import org.junit.Test

class OrderResponseTest {
 @Test fun actualFullWireResponseUsesOrdersArrayOnly() {
  val json = requireNotNull(javaClass.classLoader?.getResourceAsStream("full-order-response.json"))
      .bufferedReader().use { it.readText() }
  val data=Gson().fromJson(json,OrderData::class.java)
  assertNull(data.order)
  assertEquals(1,data.orders.size)
  assertEquals("FILLED",data.orders[0].status)
  assertTrue(data.orders[0].id.isNotBlank())
  assertEquals(1,data.fills.size)
 }
}
