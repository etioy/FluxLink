import java.util.Properties
import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

// Local releases use an external keystore and process-only credentials.
// The isolated CI signing job supplies its own keystore.properties.
val keystoreProps = Properties().apply {
    val external = System.getenv("FLUXLINK_RELEASE_STORE")
    if (external != null) {
        val key = file(external).canonicalFile
        require(key.isFile && !key.toPath().startsWith(rootDir.parentFile.canonicalFile.toPath())) {
            "A production keystore outside the repository is required."
        }
        val password = requireNotNull(System.getenv("FLUXLINK_RELEASE_PASSWORD")) {
            "Missing release signing credential."
        }
        setProperty("storeFile", key.path)
        setProperty("keyAlias", System.getenv("FLUXLINK_RELEASE_ALIAS") ?: "fluxlink")
        setProperty("storePassword", password)
        setProperty("keyPassword", System.getenv("FLUXLINK_RELEASE_KEY_PASSWORD") ?: password)
    } else {
        val f = rootProject.file("keystore.properties")
        if (f.exists()) f.inputStream().use { load(it) }
    }
}

android {
    namespace = "com.fluxlink.downloader"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.fluxlink.downloader"
        minSdk = 26
        targetSdk = 35
        // Release builds pass these from the git tag (see scripts/build-android.sh).
        versionCode = (project.findProperty("fluxlinkVersionCode") as String?)?.toInt() ?: 10001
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
            isDebuggable = false
            isJniDebuggable = false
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
    if (name in setOf("assembleRelease", "bundleRelease", "packageRelease", "packageReleaseBundle", "signReleaseBundle") &&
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
