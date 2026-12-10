import java.util.Properties
import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

// Release signing is read from android/keystore.properties (not committed):
//   storeFile=/path/to/adm.jks
//   storePassword=…
//   keyAlias=adm
//   keyPassword=…
val keystoreProps = Properties().apply {
    val f = rootProject.file("keystore.properties")
    if (f.exists()) f.inputStream().use { load(it) }
}

android {
    namespace = "com.fluxlink.downloader"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.fluxlink.downloader"
        minSdk = 26
        targetSdk = 35
        // Release builds pass these from the git tag (see scripts/build-android.sh).
        versionCode = (project.findProperty("fluxlinkVersionCode") as String?)?.toInt() ?: 13
        versionName = (project.findProperty("fluxlinkVersionName") as String?) ?: "1.0.0"
    }

    signingConfigs {
        if (keystoreProps.isNotEmpty()) {
            create("release") {
                storeFile = file(keystoreProps.getProperty("storeFile"))
                storePassword = keystoreProps.getProperty("storePassword")
                keyAlias = keystoreProps.getProperty("keyAlias")
                keyPassword = keystoreProps.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = signingConfigs.findByName("release")
        }
    }

    // One APK per CPU type keeps downloads small (the Go engine is native code).
    splits {
        abi {
            isEnable = true
            reset()
            val arm64Only = providers.gradleProperty("fluxlinkArm64Only").orNull == "true"
            if (arm64Only) include("arm64-v8a") else include("arm64-v8a", "armeabi-v7a", "x86_64")
            isUniversalApk = !arm64Only
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

androidComponents {
    onVariants(selector().withBuildType("debug")) { variant ->
        // gomobile already strips this library with the Go linker.
        variant.packaging.jniLibs.keepDebugSymbols.add("**/libgojni.so")
    }
}

tasks.configureEach {
    if (name.contains("Release", ignoreCase = true) &&
        (name.startsWith("assemble") || name.startsWith("bundle") || name.startsWith("package")) &&
        keystoreProps.isEmpty()
    ) {
        doFirst { throw GradleException("Release signing is not configured; refusing debug-signing fallback") }
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
    }
}

dependencies {
    // Go engine, produced by scripts/build-android.sh (gomobile bind).
    implementation(files("libs/admmobile.aar"))
    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.activity:activity-ktx:1.9.3")
}
