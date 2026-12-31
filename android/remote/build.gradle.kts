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
    // phat-hanh.sh đưa khoá riêng vào qua biến môi trường. Ai tự dựng thì không có khoá đó, app ký bằng khoá thử của máy họ.
    val key = System.getenv("CAMERA_KHOA")
    if (key != null) signingConfigs.create("own") {
        storeFile = file(key)
        storePassword = System.getenv("CAMERA_MAT_KHAU")
        keyAlias = "camera"
        keyPassword = storePassword
    }
    buildTypes {
        release { signingConfig = signingConfigs.getByName(if (key != null) "own" else "debug") }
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
