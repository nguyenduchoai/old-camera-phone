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
    buildTypes {
        // Ký tạm bằng khoá thử của máy này để cài thẳng được. Đổi khoá về sau thì phải gỡ app cài lại.
        release { signingConfig = signingConfigs.getByName("debug") }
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
