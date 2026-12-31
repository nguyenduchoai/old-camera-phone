package ai.bizino.camera.host

import ai.bizino.camera.common.Schedule
import ai.bizino.camera.common.ScheduleWords
import ai.bizino.camera.common.askSchedule
import ai.bizino.camera.common.canSaveClips
import ai.bizino.camera.common.describe
import ai.bizino.camera.common.fitColumn
import ai.bizino.camera.host.Status.Stage
import ai.bizino.camera.host.databinding.CameraRowBinding
import ai.bizino.camera.host.databinding.SetupBinding
import android.Manifest
import android.app.AlertDialog
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.KeyEvent
import android.os.PowerManager
import android.provider.Settings as Android
import android.text.format.Formatter
import android.view.View
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts.RequestPermission
import androidx.core.view.isVisible
import kotlin.concurrent.thread

/** Mọi thứ phải chỉnh: tên, mức giữ hình, mã QR, quyền, giờ chép. Mở từ màn xem, xong thì đóng lại. */
class SetupActivity : ComponentActivity() {
    private lateinit var ui: SetupBinding
    private lateinit var settings: Settings
    private var drawnCode = ""

    private val camera = StartCamera(this)
    private val askNotice = registerForActivityResult(RequestPermission()) { drawScreen() }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        settings = Settings(this)
        ui = SetupBinding.inflate(layoutInflater)
        setContentView(ui.root)
        ui.root.fitColumn()

        ui.name.setText(settings.name)
        ui.gb.setText(settings.keepGB.toString())
        ui.days.setText(settings.keepDays.toString())
        ui.back.setOnClickListener { finish() }
        ui.go.setOnClickListener { go() }
        ui.turn.setOnClickListener { HostService.running?.turn() }
        ui.allow.setOnClickListener { startActivity(Intent(Android.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)) }
        ui.stop.setOnClickListener {
            AlertDialog.Builder(this).setMessage("Dừng quay? Máy sẽ không ghi hình và không xem được từ xa cho tới khi bật lại tại đây.")
                .setPositiveButton("Dừng quay") { _, _ -> HostService.running?.shutdown(null) }.setNegativeButton("Quay tiếp", null).show()
        }
        ui.cameraAdd.setOnClickListener { addCamera() }
        ui.cameraAddress.setOnEditorActionListener { _, _, key ->
            if (key == null || key.action == KeyEvent.ACTION_DOWN) addCamera() // bàn phím rời báo cả lúc nhấn lẫn lúc nhả
            true
        }
        ui.screen.isChecked = settings.screen
        ui.screen.setOnCheckedChangeListener { _, on -> allowScreen(on) }
        ui.screenGo.setOnClickListener { finishScreen() }
        ui.screenApp.setOnClickListener { openAppInfo() }
        ScreenService.changed.observe(this) { drawScreen() }
        ScreenService.watcher.observe(this) { drawScreen() }
        ui.gallery.isChecked = settings.gallery
        ui.gallery.setOnCheckedChangeListener { _, on ->
            settings.gallery = on
            HostService.running?.galleryChanged()
            countCopied()
        }
        ui.galleryHours.setOnClickListener {
            val words = ScheduleWords("Giờ chép vào thư viện ảnh", "chép", "Ngoài giờ, máy vẫn quay, vẫn ghi hình và vẫn báo chuyển động.")
            askSchedule(this, words, Schedule.parse(settings.galleryHours)) { settings.galleryHours = it?.save(); drawGallery() }
        }
        ui.people.isChecked = settings.onlyPeople
        ui.people.setOnCheckedChangeListener { _, on ->
            settings.onlyPeople = on
            HostService.running?.peopleChanged()
        }
        People.state.observe(this, ::drawPeople)
        ui.noBattery.isChecked = settings.noBattery
        ui.noBattery.setOnCheckedChangeListener { _, on ->
            settings.noBattery = on
            HostService.running?.batteryChanged()
        }
        if (canSaveClips()) HostGallery.state.observe(this) { drawGallery() }
        HostService.status.observe(this, ::draw)
        HostService.peek.observe(this) { ui.peek.setImageBitmap(it) }
    }

    override fun onStart() {
        super.onStart()
        HostService.running?.peeking(true)
        draw(HostService.status.value!!)
        drawCameras()
        countCopied()
    }

    override fun onStop() {
        HostService.running?.peeking(false)
        super.onStop()
    }

    private fun go() {
        val s = HostService.status.value!!
        if (s.stage == Stage.LOGIN) {
            runCatching { startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(s.url))) }
                .onFailure { ui.trouble.text = "Máy này không mở được trình duyệt. Quét mã bằng điện thoại khác để đăng nhập."; ui.trouble.isVisible = true }
            return
        }
        if (save()) camera.go()
    }

    // ---- camera khác trên màn này ----

    private fun addCamera() {
        val (list, result) = addCamera(settings.cameras, ui.cameraAddress.text.toString(), HostService.status.value!!.url)
        ui.cameraTrouble.text = when (result) {
            Added.OK -> ""
            Added.NOT_HOST -> "Địa chỉ này không phải của Camera Host. Nhập đúng dòng dưới mã QR của máy kia, dạng 100.x.y.z."
            Added.SELF -> "Đây là địa chỉ của chính máy này, camera của nó đã có sẵn trên màn."
            Added.ALREADY -> "Máy này đã có trong danh sách."
        }
        ui.cameraTrouble.isVisible = result != Added.OK
        if (result != Added.OK) return
        settings.cameras = list
        ui.cameraAddress.text.clear()
        drawCameras()
    }

    private fun drawCameras() {
        ui.cameras.removeAllViews()
        for (c in settings.cameras) {
            val row = CameraRowBinding.inflate(layoutInflater, ui.cameras, true)
            row.name.text = c.name
            row.address.text = c.url
            row.address.isVisible = c.name !in c.url // chưa biết tên thì hai dòng giống nhau
            row.remove.contentDescription = "Bỏ ${c.name}"
            row.remove.setOnClickListener {
                AlertDialog.Builder(this).setMessage("Bỏ ${c.name} khỏi màn này? Máy đó vẫn quay và ghi hình như cũ.")
                    .setPositiveButton("Bỏ") { _, _ -> settings.cameras = settings.cameras.filter { it.url != c.url }; drawCameras() }
                    .setNegativeButton("Giữ lại", null).show()
            }
        }
    }

    // ---- cho điều khiển màn hình ----

    private fun allowScreen(on: Boolean) {
        settings.screen = on
        ScreenService.gate.wanted = on
        ScreenService.changed.value = Unit
        if (on && Build.VERSION.SDK_INT >= 33 && !ScreenService.canTell(this)) askNotice.launch(Manifest.permission.POST_NOTIFICATIONS)
    }

    private fun finishScreen() {
        if (ScreenService.gate.granted) startActivity(Intent(Android.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Android.EXTRA_APP_PACKAGE, packageName))
        else startActivity(Intent(Android.ACTION_ACCESSIBILITY_SETTINGS))
    }

    private fun drawScreen() {
        val s = HostService.status.value!!
        val gate = ScreenService.gate
        val told = ScreenService.canTell(this)
        val who = ScreenService.watcher.value
        ui.screenBox.isVisible = s.stage == Stage.READY
        ui.screen.isEnabled = ScreenService.supported
        ui.screenLine.text = when {
            !ScreenService.supported -> "Máy này chạy Android cũ hơn 11 nên không điều khiển màn hình từ xa được."
            !settings.screen -> "Xem và chạm màn hình máy này từ app Camera Remote. Ai dùng tài khoản ${s.owner} sẽ thấy cả tin nhắn và mã OTP trên máy."
            !gate.granted -> "Còn một bước: bấm nút dưới, tìm dòng Điều khiển màn hình từ xa rồi bật lên. Trên máy Samsung, dòng này nằm trong mục Ứng dụng đã cài đặt."
            !told -> "Thông báo của app đang tắt. Bật lại mới vào màn hình được, để máy này luôn báo khi có người vào."
            !who.isNullOrEmpty() -> "$who đang xem và chạm được màn hình này."
            else -> "Đang bật cho tài khoản ${s.owner}. Có người vào thì máy này hiện thông báo."
        }
        val step = ScreenService.supported && settings.screen && !(gate.granted && told)
        ui.screenGo.isVisible = step
        ui.screenGo.text = if (gate.granted) "Mở cài đặt thông báo" else "Mở cài đặt Trợ năng"
        // Android 13 trở lên khoá quyền Trợ năng của app cài từ tệp APK cho tới khi mở khoá ở trang thông tin app.
        val locked = step && !gate.granted && Build.VERSION.SDK_INT >= 33
        ui.screenHelp.isVisible = locked
        ui.screenApp.isVisible = locked
    }

    private fun drawPeople(state: People.State) {
        // Lúc nào cũng có đúng một dòng: dòng này hiện rồi mất thì công tắc chạy khỏi tay người đang bấm.
        ui.peopleState.text = when (state) {
            People.State.OFF -> "Đang báo mọi chuyển động."
            People.State.OPENING -> "Đang mở phần nhận người."
            People.State.NPU -> "Đang nhận người bằng NPU của máy này."
            People.State.CPU -> "Đang nhận người bằng CPU, máy này không có NPU phù hợp."
            People.State.FAILED -> "Không mở được phần nhận người, đang báo mọi chuyển động."
        }
        ui.peopleState.setTextColor(getColor(if (state == People.State.FAILED) ai.bizino.camera.common.R.color.bad else ai.bizino.camera.common.R.color.soft))
    }

    // ---- tự chép vào thư viện ảnh ----

    private fun countCopied() {
        if (canSaveClips() && settings.gallery) thread { HostGallery(this, settings).tell(HostGallery.state.value?.failed == true) }
        drawGallery()
    }

    private fun drawGallery() {
        val stage = HostService.status.value!!.stage
        ui.galleryBox.isVisible = canSaveClips() && (stage == Stage.OFF || stage == Stage.READY)
        val copied = if (canSaveClips()) HostGallery.state.value else null
        val today = copied?.today
        ui.galleryLine.text = when {
            !settings.gallery -> "Mỗi lần có chuyển động, app cất khoảng 25 giây hình vào album Camera Host. Google Photos trên máy này sao lưu album đó thì mất máy vẫn còn hình."
            today == null || today.clips == 0 -> "Hôm nay chưa có đoạn nào trong album."
            else -> "Album đang có ${today.clips} đoạn của hôm nay, ${Formatter.formatShortFileSize(this, today.bytes)}."
        }
        ui.galleryTrouble.isVisible = settings.gallery && copied?.failed == true
        ui.galleryHours.isVisible = settings.gallery
        ui.galleryHours.text = "Giờ chép: ${Schedule.parse(settings.galleryHours)?.let(::describe) ?: "lúc nào cũng chép"}"
        ui.galleryHelp.isVisible = settings.gallery
    }

    /** Cất tên và mức giữ hình. Chỉ sửa được lúc đang tắt, vì trạm đọc chúng một lần khi khởi động. */
    private fun save(): Boolean {
        val gb = ui.gb.text.toString().toIntOrNull() ?: 0
        val days = ui.days.text.toString().toIntOrNull() ?: 0
        if (gb < 1 || days < 1) {
            ui.trouble.text = "Mức giữ hình phải từ 1 GB và 1 ngày trở lên."
            ui.trouble.isVisible = true
            return false
        }
        settings.name = ui.name.text.toString()
        settings.keepGB = gb
        settings.keepDays = days
        return true
    }

    private fun draw(s: Status) {
        val off = s.stage == Stage.OFF
        val ready = s.stage == Stage.READY
        ui.title.text = when (s.stage) {
            Stage.OFF -> "Biến máy này thành camera"
            Stage.STARTING -> "Đang khởi động"
            Stage.LOGIN -> "Đăng nhập Tailscale"
            Stage.READY -> if (s.capturing) "Đang quay" else "Đang tạm dừng quay"
        }
        ui.line.text = when (s.stage) {
            Stage.OFF -> "Máy sẽ quay, lưu hình ngay trong máy và cho xem từ xa qua Tailscale."
            Stage.STARTING -> "Chờ vài giây."
            Stage.LOGIN -> "Chỉ làm một lần. Bấm nút bên dưới, hoặc quét mã bằng điện thoại khác. Dùng đúng tài khoản Tailscale của điện thoại sẽ xem."
            Stage.READY -> "Mở app Camera Remote trên điện thoại xem rồi quét mã này. Có thể tắt màn hình máy này, camera vẫn quay."
        }
        val trouble = s.trouble ?: s.health?.takeIf { ready }?.let(::describe)
        if (ui.trouble.text.toString() != trouble.orEmpty()) ui.trouble.text = trouble // đặt lại chữ cũ thì trình đọc màn hình đọc lại mãi
        ui.trouble.isVisible = trouble != null

        val code = if (ready || s.stage == Stage.LOGIN) s.url else ""
        if (code != drawnCode) {
            drawnCode = code
            ui.code.setImageBitmap(if (code.isEmpty()) null else qr(code, 720))
        }
        ui.code.isVisible = code.isNotEmpty()
        ui.code.contentDescription = if (ready) "Mã QR để app Remote quét" else "Mã QR mở trang đăng nhập Tailscale"
        ui.address.isVisible = ready
        ui.address.text = "${s.url}\nTài khoản: ${s.owner}"

        ui.go.isVisible = off || s.stage == Stage.LOGIN
        ui.go.text = if (off) "Bắt đầu quay" else "Mở trang đăng nhập"
        ui.view.isVisible = ready
        ui.wallBox.isVisible = ready // cần biết địa chỉ của chính máy này mới tránh được việc thêm nhầm nó
        ui.setup.isVisible = off
        ui.powerBox.isVisible = off || ready
        ui.peopleBox.isVisible = off || ready
        ui.space.text = "Chạm mức nào trước thì xoá hình cũ nhất. Máy còn trống ${settings.freeGB()} GB."
        val unlimited = getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(packageName)
        ui.battery.isVisible = ready && !unlimited
        ui.allow.isVisible = ready && !unlimited
        ui.stop.isVisible = !off
        drawScreen()
        drawGallery()
        if (ready) HostService.running?.peeking(true)
    }
}
