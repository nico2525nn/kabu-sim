package com.kabusim.app

import android.app.Application
import com.kabusim.app.data.ApiClient
import com.kabusim.app.data.SessionStore

object AppGraph {
    lateinit var store: SessionStore
        private set
    lateinit var api: ApiClient
        private set

    fun init(app: Application) {
        store = SessionStore(app)
        api = ApiClient(store.baseUrl())
    }
}

class KabuSimApplication : Application() {
    override fun onCreate() {
        super.onCreate()
        AppGraph.init(this)
    }
}
