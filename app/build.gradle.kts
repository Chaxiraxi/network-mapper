plugins {
    alias(libs.plugins.android.application)
}

android {
    namespace = "ch.chaxiraxi.networkmapper"
    compileSdk {
        version = release(37)
    }

    defaultConfig {
        applicationId = "ch.chaxiraxi.networkmapper"
        minSdk = 36
        targetSdk = 37
        versionCode = 10
        versionName = "0.10.0"

        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    buildFeatures {
        buildConfig = true
    }

    buildTypes {
        release {
            optimization {
                // The partial R8 scope can break Kotlin class access at app startup.
                enable = false
            }
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_11
        targetCompatibility = JavaVersion.VERSION_11
    }
}

dependencies {
    implementation(libs.room.runtime)
    annotationProcessor(libs.room.compiler)
    implementation(libs.okhttp.client)
    implementation(libs.mapsforge.android)
    implementation(libs.mapsforge.reader)
    implementation(libs.mapsforge.themes)
    implementation(libs.appcompat)
    implementation(libs.material)
    testImplementation(libs.junit)
    testImplementation(libs.org.json)
    androidTestImplementation(libs.espresso.core)
    androidTestImplementation(libs.ext.junit)
    androidTestImplementation(libs.okhttp.mockwebserver)
    androidTestImplementation(libs.okhttp.tls)
}
