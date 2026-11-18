plugins {
    id("core.kmp.compose")
    alias(libs.plugins.serialization) // DTO пульса карты (data/MapPulseData.kt)
}

// Opt in after provisioning dgissdk.key; existing installations retain their map.
val mapProvider = providers.gradleProperty("eventmap.mapProvider").orElse("mapbox").get()
require(mapProvider in setOf("mapbox", "2gis")) {
    "eventmap.mapProvider must be mapbox or 2gis"
}

kotlin {
    sourceSets {
        androidMain {
            kotlin.srcDir(if (mapProvider == "2gis") "src/android2gis/kotlin" else "src/androidMapbox/kotlin")
        }
        commonMain.dependencies {
            implementation(libs.compose.runtime)
            implementation(libs.compose.foundation)
            implementation(libs.compose.material3)
            implementation(libs.compose.ui)
            implementation(libs.compose.components.resources)
            implementation(libs.kotlinx.serialization.json)
            implementation(libs.androidx.lifecycle.runtimeCompose)

            implementation(libs.koin.core)
            implementation(libs.voyager.screenModel) // ScreenModel — супертип BaseScreenModel
            implementation(projects.common.core.ui)
            implementation(projects.common.core.network)
            implementation(projects.common.core.platform) // GeoProvider (гео-пинг I2)
            implementation(projects.common.core.datastore) // PulseSettings (opt-in)
            implementation(projects.common.feature.event.domain)
            // Independent services; the city screen only composes them (05_Docs/SERVICES_ARCHITECTURE_2026-11-18.md).
            implementation(projects.common.sdk.contracts)
            implementation(projects.common.service.events)
            implementation(projects.common.service.mapreports)
            implementation(projects.common.service.weather)
        }

        commonTest.dependencies {
            implementation(libs.kotlin.test)
            implementation(libs.kotlinx.coroutines.test)
            implementation(libs.ktor.client.mock)
        }

        androidMain.dependencies {
            implementation(libs.compose.uiToolingPreview)
            implementation(libs.androidx.activity.compose)
            implementation("androidx.webkit:webkit:1.14.0")
            if (mapProvider == "2gis") {
                implementation("ru.dgis.sdk:sdk-map:14.2.0")
            } else {
                implementation("com.mapbox.maps:android:11.8.0")
            }
        }
    }

    // iOS is still a placeholder; Android provider selection does not implement iOS.
}

kotlin {
    android {
        namespace = "com.eventmap.feature.map.ui"
    }
}
