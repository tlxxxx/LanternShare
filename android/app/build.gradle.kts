plugins {
    id("com.android.application")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

android {
    namespace = "dev.lanternshare.lantern_share"
    compileSdk = 36
    ndkVersion = "26.3.11579264"

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        applicationId = "dev.lanternshare.lantern_share"
        minSdk = 26
        targetSdk = 36
        // Uses the version code from pubspec.yaml. When using split APKs, 1000 * ABI_VERSION
        // is added automatically by Flutter. (https://developer.android.com/studio/build/configure-apk-splits#configure-APK-versions)
        // You can force using the value of versionCode by specifying the `-P force-version-code-ignoring-abi=true`
        // flag during build.
        versionCode = flutter.versionCode
        versionName = flutter.versionName
    }

    val keyPath = System.getenv("LANTERN_KEYSTORE")
    val password = System.getenv("LANTERN_STORE_PASSWORD")
    if (!keyPath.isNullOrBlank() && !password.isNullOrBlank()) {
        signingConfigs {
            create("lantern") {
                storeFile = file(keyPath)
                storePassword = password
                keyAlias = System.getenv("LANTERN_KEY_ALIAS") ?: "lantern"
                keyPassword = System.getenv("LANTERN_KEY_PASSWORD") ?: password
                storeType = "PKCS12"
            }
        }
    }

    buildTypes {
        release {
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"),"proguard-rules.pro")
            signingConfig = signingConfigs.findByName("lantern")
                ?: if (System.getenv("LANTERN_QA_DEBUG_SIGNING") == "1")
                    signingConfigs.getByName("debug") else null
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}


dependencies { implementation("com.journeyapps:zxing-android-embedded:4.3.0") }

