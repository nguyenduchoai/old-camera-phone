package ai.bizino.camera.remote

import ai.bizino.camera.common.ScheduleWords
import ai.bizino.camera.common.askSchedule
import ai.bizino.camera.common.canSaveClips
import ai.bizino.camera.common.describe
import ai.bizino.camera.common.fitColumn
import ai.bizino.camera.remote.databinding.HostRowBinding
import ai.bizino.camera.remote.databinding.HostsBinding
import ai.bizino.camera.remote.databinding.SavingBinding
import android.Manifest
import android.annotation.SuppressLint
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings as Android
import android.text.InputType
import android.view.View
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts.RequestPermission
import androidx.activity.result.contract.ActivityResultContracts.StartActivityForResult
import androidx.core.view.isVisible

class HostsActivity : ComponentActivity() {
    companion object {
        /** Mở để xem danh sách, đừng tự nhảy vào Host duy nhất. */
        const val LIST = "list"
    }

    private lateinit var ui: HostsBinding
    private lateinit var hosts: Hosts

    private var links = emptyMap<String, Link>()
    private var savingProblems = emptyMap<String, String>()
    private var wanted: String? = null // Host đang chờ quyền thông báo

    private val askNotify = registerForActivityResult(RequestPermission()) { ok ->
        val url = wanted ?: return@registerForActivityResult
        wanted = null
        if (ok) setAlerts(url, true) else refused()
    }

    private val scan = registerForActivityResult(StartActivityForResult()) { r ->
        r.data?.getStringExtra(ScanActivity.FOUND)?.let(::add)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        hosts = Hosts(this)
        ui = HostsBinding.inflate(layoutInflater)
        setContentView(ui.root)
        ui.root.fitColumn()
        ui.scan.setOnClickListener { scan.launch(Intent(this, ScanActivity::class.java)) }
        ui.type.setOnClickListener { type() }
        ui.allow.setOnClickListener { askBattery() }
        wanted = savedInstanceState?.getString("wanted")
        AlertService.state.observe(this) { links = it; draw() }
        SavingProblems.state.observe(this) { savingProblems = it; draw() }
        // Chỉ có một Host thì mở app là thấy hình ngay; bấm quay lại vẫn về được danh sách này.
        if (savedInstanceState == null && !intent.getBooleanExtra(LIST, false)) hosts.all().singleOrNull()?.let { open(it) }
    }

    override fun onStart() {
        super.onStart()
        draw()
    }

    /** Chờ tới lúc màn hình này thật sự ở trước mặt, vì sớm hơn thì Android có thể từ chối cho bật dịch vụ báo. */
    override fun onResume() {
        super.onResume()
        AlertService.sync(this)
    }

    override fun onSaveInstanceState(out: Bundle) {
        super.onSaveInstanceState(out)
        out.putString("wanted", wanted)
    }

    private fun draw() {
        val all = hosts.all()
        val sleepy = all.any { it.alerts } && !unlimited()
        ui.battery.isVisible = sleepy
        ui.allow.isVisible = sleepy
        ui.title.text = if (all.isEmpty()) "Xem camera từ xa" else "Camera của tôi"
        ui.line.text = if (all.isEmpty()) "Trên điện thoại cũ, mở app Camera Host và bấm Bắt đầu quay, rồi quét mã QR hiện ra. Chỉ cần quét một lần." else ""
        ui.line.visibility = if (all.isEmpty()) View.VISIBLE else View.GONE
        ui.list.removeAllViews()
        for (h in all) {
            val row = HostRowBinding.inflate(layoutInflater, ui.list, true)
            row.name.text = h.name
            row.url.text = h.url.substringAfter("://")
            row.open.setOnClickListener { open(h) }
            row.alerts.isChecked = h.alerts
            row.alerts.setOnCheckedChangeListener { _, on -> if (on) allowThenAlert(h.url) else setAlerts(h.url, false) }
            row.schedule.isVisible = h.alerts
            row.schedule.text = "Giờ báo chuyển động: ${h.schedule?.let(::describe) ?: "lúc nào cũng báo"}"
            row.schedule.setOnClickListener {
                val words = ScheduleWords("Giờ báo chuyển động: ${h.name}", "báo", "Ngoài giờ, camera vẫn ghi hình và lưu sự kiện. Mất camera, nóng máy, mất điện thì lúc nào cũng báo.")
                askSchedule(this, words, h.schedule) { hosts.setSchedule(h.url, it); AlertService.sync(this); draw() }
            }
            row.saving.isVisible = h.alerts && canSaveClips()
            row.saving.text = "Tự lưu hình về máy này: ${describe(h.saving)}"
            row.saving.setOnClickListener { askSaving(h) }
            val problem = savingProblems[h.url]
            row.problem.isVisible = row.saving.isVisible && h.saving != Saving.OFF && problem != null
            row.problem.text = problem
            val link = links[h.url]
            row.link.isVisible = h.alerts && link != null
            row.link.text = link?.let(::describe)
            row.remove.contentDescription = "Xoá ${h.name}"
            row.remove.setOnClickListener {
                AlertDialog.Builder(this).setMessage("Xoá ${h.name} khỏi máy này? Hình đã ghi trên Host vẫn còn, quét lại mã là xem được.")
                    .setPositiveButton("Xoá") { _, _ -> hosts.remove(h.url); AlertService.clear(this, h.url); AlertService.sync(this); draw() }.setNegativeButton("Giữ lại", null).show()
            }
        }
    }

    private fun askSaving(h: SavedHost) {
        val ui = SavingBinding.inflate(layoutInflater)
        val choices = mapOf(Saving.OFF to ui.off, Saving.WIFI to ui.wifi, Saving.ALWAYS to ui.anytime)
        ui.choice.check(choices.getValue(h.saving).id)
        AlertDialog.Builder(this).setTitle("Tự lưu hình: ${h.name}").setView(ui.root).setPositiveButton("Lưu") { _, _ ->
            hosts.setSaving(h.url, choices.entries.first { it.value.isChecked }.key)
            AlertService.sync(this)
            draw()
        }.setNegativeButton("Huỷ", null).show()
    }

    private fun allowThenAlert(url: String) {
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            wanted = url
            askNotify.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else setAlerts(url, true)
    }

    private fun setAlerts(url: String, on: Boolean) {
        hosts.setAlerts(url, on)
        AlertService.sync(this)
        draw()
        if (on && !unlimited()) askBattery()
    }

    private fun unlimited() = getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(packageName)

    /** Không có quyền này thì máy ngủ sâu là Android cắt mạng của app, tin báo ban đêm sẽ tới muộn hàng giờ. */
    @SuppressLint("BatteryLife")
    private fun askBattery() {
        runCatching { startActivity(Intent(Android.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.fromParts("package", packageName, null))) }
            .onFailure { startActivity(Intent(Android.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)) }
    }

    private fun refused() {
        draw() // trả công tắc về tắt
        AlertDialog.Builder(this).setMessage("App cần quyền thông báo mới báo được khi có chuyển động hoặc camera trục trặc.")
            .setPositiveButton("Mở cài đặt") { _, _ -> startActivity(Intent(Android.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Android.EXTRA_APP_PACKAGE, packageName)) }
            .setNegativeButton("Để sau", null).show()
    }

    private fun type() {
        val pad = (20 * resources.displayMetrics.density).toInt()
        val field = EditText(this).apply { hint = "100.64.0.2"; inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI }
        AlertDialog.Builder(this).setTitle("Địa chỉ ghi dưới mã QR, hoặc đường dẫn mời")
            .setView(FrameLayout(this).apply { setPadding(pad, 0, pad, 0); addView(field) })
            .setPositiveButton("Lưu") { _, _ ->
                add(field.text.toString())
            }.setNegativeButton("Bỏ qua", null).show()
    }

    private fun add(text: String) {
        val url = hostAddress(text) ?: return Toast.makeText(this, "Đây không phải địa chỉ của Host", Toast.LENGTH_LONG).show()
        open(hosts.add(url), inviteCode(text))
    }

    private fun open(h: SavedHost, invite: String? = null) =
        startActivity(Intent(this, ViewerActivity::class.java).putExtra(ViewerActivity.HOST, h.url).putExtra(ViewerActivity.INVITE, invite))
}

private fun describe(s: Saving) = when (s) {
    Saving.OFF -> "tắt"
    Saving.WIFI -> "khi có Wi-Fi"
    Saving.ALWAYS -> "lúc nào cũng lưu"
}
