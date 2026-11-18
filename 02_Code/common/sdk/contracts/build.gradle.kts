// Shared contract of the EventMap services: plain types and ports only.
// No Ktor, Koin or Compose here, so any service (or a third-party app) can depend on it.
plugins {
    id("core.kmp")
    alias(libs.plugins.serialization)
}
kotlin {
    sourceSets {
        commonMain.dependencies {
            api(libs.kotlinx.coroutines.core)
            api(libs.kotlinx.serialization.json)
        }
        commonTest.dependencies {
            implementation(libs.kotlin.test)
        }
    }
}
kotlin {
    android {
        namespace = "com.eventmap.sdk.contracts"
    }
}
