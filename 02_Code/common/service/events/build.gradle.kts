// Events service: live feed, curated fallback, «Предложить событие». Depends on the contract only.
plugins {
    id("core.kmp")
    alias(libs.plugins.serialization)
}
kotlin {
    sourceSets {
        commonMain.dependencies {
            api(projects.common.sdk.contracts)
        }
        commonTest.dependencies {
            implementation(libs.kotlin.test)
            implementation(libs.kotlinx.coroutines.test)
        }
    }
}
kotlin {
    android {
        namespace = "com.eventmap.service.events"
    }
}
