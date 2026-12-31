plugins { id("com.android.application") }
android {
    namespace = "ai.bizino.camera.host"
    compileSdk = 36
    defaultConfig {
        applicationId = "ai.bizino.camera.host"
        minSdk = 26 // Tailscale cần Android 8 trở lên
        targetSdk = 36
        versionCode = 12
        versionName = "0.12"
        ndk { abiFilters += "arm64-v8a" } // thư viện trạm chỉ dựng cho máy 64 bit
    }
    packaging {
        jniLibs {
            useLegacyPackaging = true // NPU tự mở tệp thư viện theo đường dẫn, nên phải giải nén ra đĩa
            // Chỉ giữ phần NPU đời V69; các đời khác chạy bằng CPU. Đổi thì sửa cả PersonFinder.CHIPS.
            excludes += listOf("**/libQnnDsp*", "**/libQnnGpu*", "**/libQnnHtpV68*", "**/libQnnHtpV7*", "**/libQnnHtpV8*")
        }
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
    implementation(project(":person"))
    implementation("androidx.activity:activity:1.11.0")
    implementation("androidx.camera:camera-camera2:1.5.3")
    implementation("androidx.camera:camera-lifecycle:1.5.3")
    implementation("com.google.zxing:core:3.5.3")
    implementation("androidx.lifecycle:lifecycle-service:2.9.3")
    implementation(":tram@aar")
    testImplementation("junit:junit:4.13.2")
}
