plugins { id("com.android.library") }
android {
    namespace = "ai.bizino.camera.person"
    compileSdk = 36
    defaultConfig {
        minSdk = 26
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }
    androidResources { noCompress += "tflite" }
    packaging {
        jniLibs {
            useLegacyPackaging = true // NPU tự mở tệp thư viện theo đường dẫn, nên phải giải nén ra đĩa
            excludes += listOf("**/libQnnDsp*", "**/libQnnGpu*", "**/libQnnHtpV68*", "**/libQnnHtpV7*", "**/libQnnHtpV8*") // như app Host
        }
    }
}
dependencies {
    implementation("com.google.ai.edge.litert:litert:1.4.2")
    implementation("com.qualcomm.qti:qnn-runtime:2.53.0")
    implementation("com.qualcomm.qti:qnn-litert-delegate:2.53.0")
    androidTestImplementation("androidx.test:runner:1.6.2")
    androidTestImplementation("androidx.test.ext:junit:1.2.1")
}
