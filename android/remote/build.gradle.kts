plugins { id("com.android.application") }
android {
    namespace = "ai.bizino.camera.remote"
    compileSdk = 36
    defaultConfig {
        applicationId = "ai.bizino.camera.remote"
        minSdk = 26 // Tailscale cần Android 8 trở lên
        targetSdk = 36
        versionCode = 8
        versionName = "0.8"
    }
    buildFeatures { viewBinding = true; buildConfig = true }
    buildTypes {
        // Ký tạm bằng khoá thử của máy này để cài thẳng được. Đổi khoá về sau thì phải gỡ app cài lại.
        release { signingConfig = signingConfigs.getByName("debug") }
    }
}
dependencies {
    implementation(project(":common"))
    implementation("androidx.activity:activity:1.11.0")
    implementation("androidx.camera:camera-camera2:1.5.3")
    implementation("androidx.camera:camera-lifecycle:1.5.3")
    implementation("com.google.zxing:core:3.5.3")
    implementation("androidx.camera:camera-view:1.5.3")
    testImplementation("junit:junit:4.13.2")
}
