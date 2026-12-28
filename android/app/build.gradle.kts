plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.kapt")
}

android {
    namespace = "dev.autohub.app"
    compileSdk = 35
    signingConfigs {
        named("debug") {
            val keystorePath = providers.gradleProperty("autohubKeystoreFile").orNull
            storeFile = if (!keystorePath.isNullOrBlank()) file(keystorePath) else file("debug.keystore")
            storePassword = providers.gradleProperty("autohubStorePassword").getOrElse("android")
            keyAlias = providers.gradleProperty("autohubKeyAlias").getOrElse("androiddebugkey")
            keyPassword = providers.gradleProperty("autohubKeyPassword").getOrElse("android")
        }
    }
    defaultConfig {
        val isolated = providers.gradleProperty("autohubIsolated").orNull == "true"
        applicationId = if (isolated) "dev.autohub.app.verify" else "dev.autohub.app"
        manifestPlaceholders["appLabel"] = if (isolated) "AutoHub Test" else "AutoHub"
        minSdk = 30
        targetSdk = 35
        versionCode = providers.gradleProperty("autohubVersionCode").orNull?.toInt() ?: 10
        versionName = providers.gradleProperty("autohubVersionName").getOrElse("0.2.8")
        ndk { abiFilters += "arm64-v8a" }
        val publicKey = providers.gradleProperty("autohubPublicKey").orElse("").get()
        require(publicKey.matches(Regex("[A-Za-z0-9+/=]*"))) { "autohubPublicKey must be base64" }
        buildConfigField("String", "PLUGIN_PUBLIC_KEY", "\"$publicKey\"")
    }
    buildFeatures { compose = true; aidl = true; buildConfig = true }
    androidResources { noCompress += listOf("ocrpack", "pypack") }
    packaging {
        jniLibs {
            useLegacyPackaging = true
            // The upstream ARM64 binaries must survive packaging byte for byte.
            keepDebugSymbols += "**/arm64-v8a/*.so"
        }
    }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
    kotlinOptions { jvmTarget = "17" }
}

tasks.named("preBuild") {
    doFirst {
        check(file("src/main/assets/maa-ocr/zh-cn.ocrpack").isFile) { "Run scripts/setup-maa.ps1 to prepare the bundled OCR models." }
    }
}

dependencies {
    implementation(platform("androidx.compose:compose-bom:2025.05.01"))
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended")
    implementation("androidx.activity:activity-compose:1.10.1")
    implementation("androidx.room:room-ktx:2.7.1")
    kapt("androidx.room:room-compiler:2.7.1")
    implementation("androidx.work:work-runtime-ktx:2.10.1")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    implementation("com.github.topjohnwu.libsu:service:6.0.0")
    implementation("dev.rikka.shizuku:api:13.1.5")
    implementation("dev.rikka.shizuku:provider:13.1.5")
    implementation("com.google.zxing:core:3.5.3")
    testImplementation("junit:junit:4.13.2")
    implementation("net.java.dev.jna:jna:5.18.1@aar")
}
