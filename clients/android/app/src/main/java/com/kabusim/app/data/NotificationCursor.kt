package com.kabusim.app.data

import android.content.Context

/** Durable keyset cursor for unread notification delivery. Scoped to the
 * server+user identity so a new login never resumes another user's backlog. */
object NotificationCursor {
    private const val PREFS = "kabu-notification-cursors"

    private fun key(identity: String): String = identity

    fun load(context: Context, identity: String): Pair<String, String>? {
        val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val value = prefs.getString(key(identity), null) ?: return null
        val parts = value.split("\u0000", limit = 2)
        if (parts.size != 2 || parts[0].isBlank()) return null
        return parts[0] to parts[1]
    }

    fun save(context: Context, identity: String, before: String, beforeId: String) {
        if (before.isBlank()) {
            clear(context, identity)
            return
        }
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
            .putString(key(identity), before + "\u0000" + beforeId).apply()
    }

    fun clear(context: Context, identity: String) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().remove(key(identity)).apply()
    }

    fun clearAll(context: Context) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().clear().apply()
    }
}
