package ai.bizino.camera.host

import android.Manifest
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings as Android
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts.RequestMultiplePermissions

/** Xin quyền rồi bật dịch vụ quay. Màn xem và màn cấu hình cùng dùng. Phải tạo lúc màn hình đang dựng. */
class StartCamera(private val at: ComponentActivity) {
    private val ask = at.registerForActivityResult(RequestMultiplePermissions()) { if (allowed()) launch() else refuse() }

    fun go() {
        if (allowed()) launch()
        else ask.launch(if (Build.VERSION.SDK_INT >= 33) arrayOf(Manifest.permission.CAMERA, Manifest.permission.POST_NOTIFICATIONS) else arrayOf(Manifest.permission.CAMERA))
    }

    private fun allowed() = at.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED

    private fun launch() {
        val i = Intent(at, HostService::class.java)
        if (BuildConfig.DEBUG) i.putExtra(HostService.CONTROL_URL, at.intent.getStringExtra(HostService.CONTROL_URL)) // thử với máy điều phối giả
        at.startForegroundService(i)
    }

    private fun refuse() {
        AlertDialog.Builder(at).setMessage("App cần quyền máy ảnh mới quay được.")
            .setPositiveButton("Mở cài đặt") { _, _ -> at.openAppInfo() }
            .setNegativeButton("Để sau", null).show()
    }
}

fun ComponentActivity.openAppInfo() =
    startActivity(Intent(Android.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
