plugins { id("com.android.library") }
android {
    namespace = "ai.bizino.camera.common"
    compileSdk = 36
    defaultConfig { minSdk = 26 }
    buildFeatures { viewBinding = true }
}

dependencies { implementation("androidx.core:core-ktx:1.16.0") }
