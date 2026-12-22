import java.util.Properties

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

// Release signing is opt-in. Provide either environment variables or an
// untracked keystore.properties file (see keystore.properties.example).
// Without them the build stays unsigned instead of failing or embedding a
// shared/debug key.
val signingProps = Properties().apply {
    val file = rootProject.file("keystore.properties")
    if (file.exists()) file.inputStream().use { load(it) }
}
fun signingValue(key: String): String? =
    (signingProps.getProperty(key) ?: System.getenv(key))?.takeIf { it.isNotBlank() }
val releaseStoreFile = signingValue("KABU_RELEASE_STORE_FILE")
val releaseStorePassword = signingValue("KABU_RELEASE_STORE_PASSWORD")
val releaseKeyAlias = signingValue("KABU_RELEASE_KEY_ALIAS")
val releaseKeyPassword = signingValue("KABU_RELEASE_KEY_PASSWORD")
val hasReleaseSigning = releaseStoreFile != null && releaseStorePassword != null &&
    releaseKeyAlias != null && releaseKeyPassword != null

android {
    namespace = "com.kabusim.app"
    compileSdk = 37

    defaultConfig {
        applicationId = "com.kabusim.app"
        minSdk = 26
        targetSdk = 37
        versionCode = 10
        versionName = "0.2.8"
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        manifestPlaceholders["usesCleartext"] = "false"
        buildConfigField("String", "DEFAULT_API_URL", "\"\"")
    }

    buildTypes {
        debug {
            manifestPlaceholders["usesCleartext"] = "true"
            buildConfigField("String", "DEFAULT_API_URL", "\"http://10.0.2.2:8080/api/v1\"")
        }
        release {
            // R8 drops unused code (most of material-icons-extended) and resources.
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (hasReleaseSigning) {
                signingConfig = signingConfigs.create("release") {
                    storeFile = file(releaseStoreFile!!)
                    storePassword = releaseStorePassword
                    keyAlias = releaseKeyAlias
                    keyPassword = releaseKeyPassword
                }
            }
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    buildFeatures { compose = true; buildConfig = true }
    // The UI is Japanese only; drop library translations for other locales.
    androidResources { localeFilters += listOf("ja", "en") }
    packaging { resources.excludes += "/META-INF/{AL2.0,LGPL2.1}" }
    // Not distributed through Play, so the encrypted dependency report is dead weight.
    dependenciesInfo { includeInApk = false; includeInBundle = false }
}


dependencies {
    implementation(platform("androidx.compose:compose-bom:2026.09.00"))
    implementation("androidx.core:core-ktx:1.17.0")
    implementation("androidx.activity:activity-compose:1.11.0")
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.material3:material3:1.5.0")
    implementation("androidx.compose.material:material-icons-extended")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.9.4")
    implementation("androidx.lifecycle:lifecycle-process:2.9.4")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.9.4")
    implementation("androidx.navigation:navigation-compose:2.9.4")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("com.google.code.gson:gson:2.11.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    implementation("androidx.work:work-runtime-ktx:2.11.0")
    testImplementation("junit:junit:4.13.2")
    testImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
    androidTestImplementation(platform("androidx.compose:compose-bom:2026.09.00"))
    androidTestImplementation("androidx.compose.ui:ui-test-junit4")
    androidTestImplementation("androidx.test.ext:junit:1.3.0")
    androidTestImplementation("androidx.test:runner:1.8.0-alpha04")
    androidTestImplementation("androidx.test:rules:1.8.0-alpha04")
    androidTestImplementation("androidx.test.espresso:espresso-core:3.8.0-alpha04")
    androidTestImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    androidTestImplementation("androidx.work:work-testing:2.11.0")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
    debugImplementation("androidx.compose.ui:ui-tooling")
}

// Instrumentation needs POST_NOTIFICATIONS on a fresh install. Grant it right
// after the debug APK install; no UiAutomation/device session is stolen.
tasks.matching { it.name == "installDebug" }.configureEach {
    doLast {
        ProcessBuilder("adb", "shell", "pm", "grant", "com.kabusim.app", "android.permission.POST_NOTIFICATIONS")
            .inheritIO().start().waitFor()
    }
}
