package com.kabusim.app

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import android.os.LocaleList
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.lifecycle.viewmodel.compose.viewModel
import com.kabusim.app.ui.AppViewModel
import com.kabusim.app.ui.KabuSimApp
import com.kabusim.app.ui.KabuSimTheme
import java.util.Locale

class MainActivity : ComponentActivity() {
    override fun attachBaseContext(newBase: Context) {
        // The app's copy is Japanese. Use Japanese shaping even if the device
        // would otherwise fall back to Chinese glyph forms for shared kanji.
        val japanese = Configuration(newBase.resources.configuration).apply {
            setLocales(LocaleList(Locale.JAPAN))
        }
        super.attachBaseContext(newBase.createConfigurationContext(japanese))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        if (Build.VERSION.SDK_INT >= 37 && checkSelfPermission(Manifest.permission.ACCESS_LOCAL_NETWORK) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(arrayOf(Manifest.permission.ACCESS_LOCAL_NETWORK), 7)
        }
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 8)
        }
        setContent {
            KabuSimTheme {
                val vm: AppViewModel = viewModel()
                KabuSimApp(vm)
            }
        }
    }
}
