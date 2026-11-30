buildscript {
    repositories {
        google()
        mavenCentral()
    }
    configurations.classpath {
        resolutionStrategy.eachDependency {
            when {
                requested.group == "org.apache.commons" &&
                    requested.name == "commons-compress" -> {
                    useVersion("1.28.0")
                    because("Use a non-vulnerable Commons Compress release in the Android build plugin graph.")
                }
                requested.group == "io.netty" -> {
                    useVersion("4.1.141.Final")
                    because("Use a non-vulnerable Netty release in the Android build plugin graph.")
                }
            }
        }
    }
    dependencies {
        classpath("com.android.tools.build:gradle:8.13.2")
        classpath("org.jetbrains.kotlin:kotlin-gradle-plugin:2.4.21")
    }
}

allprojects {
    configurations.configureEach {
        resolutionStrategy.eachDependency {
            when {
                requested.group == "org.apache.commons" &&
                    requested.name == "commons-compress" -> {
                    useVersion("1.28.0")
                    because("Use a non-vulnerable Commons Compress release in Android configurations.")
                }
                requested.group == "io.netty" -> {
                    useVersion("4.1.141.Final")
                    because("Use a non-vulnerable Netty release in Android configurations.")
                }
            }
        }
    }
}
