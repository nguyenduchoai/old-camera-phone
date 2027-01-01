package ai.bizino.camera.host

import ai.bizino.camera.common.canSaveClips
import ai.bizino.camera.mobile.Finder
import ai.bizino.camera.mobile.Host
import ai.bizino.camera.mobile.Mobile
import ai.bizino.camera.mobile.Phone
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.Bitmap
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import androidx.core.app.ServiceCompat
import androidx.lifecycle.LifecycleService
import androidx.lifecycle.MutableLiveData
import org.json.JSONArray
import org.json.JSONObject
import java.net.Inet4Address
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ExecutionException
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import kotlin.math.roundToInt

/** Host đang ở bước nào, để màn hình vẽ theo. */
data class Status(
    val stage: Stage = Stage.OFF,
    val url: String = "", // đường dẫn đăng nhập ở LOGIN, địa chỉ trạm ở READY
    val owner: String = "",
    val capturing: Boolean = false,
    val rotation: Int = 0, // góc xoay để hình đứng thẳng
    val trouble: String? = null,
    val health: Health? = null,
) {
    enum class Stage { OFF, STARTING, LOGIN, READY }
}

/**
 * Giữ trạm và máy ảnh chạy khi màn hình tắt. Android chỉ cho dịch vụ dùng máy ảnh khi nó được
 * bật lúc app đang mở, nên máy khởi động lại thì phải mở app một lần.
 */
class HostService : LifecycleService(), Phone, Lens.Output {
    companion object {
        val status = MutableLiveData(Status())
        val peek = MutableLiveData<Bitmap?>()

        /** Tên trong Tailscale của máy đang nhận người giúp máy này; rỗng là không có. */
        val helper = MutableLiveData("")
        var running: HostService? = null
            private set
        private const val CHANNEL = "host"
        private const val NOTE = 1
        private const val STOP = "stop"
        const val CONTROL_URL = "control"

        /** Màn xem đang mở trên máy này; null thì không tốn công hiện hình. */
        @Volatile var live: LivePicture? = null
            set(v) {
                field = v
                running?.run { head?.let { v?.frame(it, 0) } }
            }

        /** Màn xem muốn biết máy này vừa thấy chuyển động. Gọi trên luồng giao diện. */
        var moved: (() -> Unit)? = null
    }

    private val main = Handler(Looper.getMainLooper())
    private val worker = Executors.newSingleThreadExecutor()
    private lateinit var settings: Settings
    private lateinit var lens: Lens
    private lateinit var people: People
    private val advice = Advice()
    @Volatile private var helped = false
    private val finder = Finder { (people.scoreFor(it) ?: throw Refused("không nhận được hình")).toDouble() }
    @Volatile private var host: Host? = null
    private var wake: PowerManager.WakeLock? = null
    private var wifi: WifiManager.WifiLock? = null
    private var stopping = false

    // Người dùng muốn máy ảnh chạy thế nào. Máy nóng thì tạm chạy nhẹ hơn, nguội lại về đúng ý này.
    private lateinit var wanted: Plan
    private lateinit var health: HealthWatch
    private var heat = Heat.OK
    private var opened = false
    @Volatile private var head: ByteArray? = null // phần mở đầu của luồng hình, màn xem mở sau vẫn cần
    @Volatile var lastFrame = 0L // mốc khung hình gần nhất, theo SystemClock.elapsedRealtime
        private set
    private var noted = "" // chữ đang hiện ở thông báo; nhiệt độ đổi liên tục, không gửi lại chữ cũ

    private val network = object : ConnectivityManager.NetworkCallback() {
        override fun onLinkPropertiesChanged(n: Network, p: LinkProperties) {
            val gateway = p.routes.firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }?.gateway?.hostAddress
            Mobile.networkChanged(p.interfaceName ?: "", gateway ?: "")
        }

        override fun onLost(n: Network) = Mobile.networkChanged("", "")
    }

    override fun onCreate() {
        super.onCreate()
        settings = Settings(this)
        people = People(this)
        lens = Lens(this, this, ::person, this)
        wanted = Plan(capture = true, quality = settings.quality, torch = false)
        health = HealthWatch(this, { settings.noBattery }, ::measured)
        running = this
        peopleChanged()
        getSystemService(NotificationManager::class.java)
            .createNotificationChannel(NotificationChannel(CHANNEL, "Đang làm camera", NotificationManager.IMPORTANCE_LOW))
        ScreenService.changed.observe(this) { openScreen() }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        super.onStartCommand(intent, flags, startId)
        if (intent?.action == STOP) {
            shutdown(null)
            return START_NOT_STICKY
        }
        val type = if (Build.VERSION.SDK_INT >= 30) ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA else 0
        ServiceCompat.startForeground(this, NOTE, note("Đang khởi động"), type)
        if (status.value!!.stage == Status.Stage.OFF) launch(intent?.getStringExtra(CONTROL_URL).orEmpty())
        return START_NOT_STICKY // hệ thống tự bật lại thì không được dùng máy ảnh, chỉ sinh lỗi
    }

    @Suppress("WakelockTimeout")
    private fun launch(control: String) {
        update { Status(stage = Status.Stage.STARTING) }
        wake = getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "camera:host").apply { acquire() }
        @Suppress("DEPRECATION")
        wifi = (applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager)
            .createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "camera:host").apply { acquire() }
        getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(network)
        health.start()
        val o = Mobile.newOptions()
        o.dir = filesDir.path
        o.name = settings.name
        o.rotation = settings.turn.toLong()
        o.keepGB = settings.keepGB.toLong()
        o.keepDays = settings.keepDays.toLong()
        o.controlURL = control
        o.gallery = gallery()
        worker.execute {
            try {
                host = Mobile.start(o, this)
                main.post(::openScreen)
                main.post(::peopleChanged)
            } catch (e: Exception) {
                main.post { shutdown(e.message) }
            }
        }
    }

    // ---- trạm gọi vào, từ luồng của Go ----

    override fun login(url: String) = onMain { update { it.copy(stage = Status.Stage.LOGIN, url = url) } }

    override fun ready(url: String, owner: String, https: Boolean) = onMain {
        update { it.copy(stage = Status.Stage.READY, url = url, owner = owner) }
        tellHealth()
        lens.start(settings.front, plan(wanted, heat).quality) { fail ->
            if (fail != null) {
                Log.e("HostService", "không mở được máy ảnh", fail)
                trouble("Không mở được máy ảnh")
            } else {
                opened = true
                follow()
            }
        }
    }

    override fun stopped(reason: String) = onMain { if (!stopping) shutdown(reason.ifEmpty { null }) }

    override fun keyframe() = lens.requestKeyframe()

    override fun helped(name: String) = onMain {
        if (stopping) return@onMain
        helped = name.isNotEmpty()
        helper.value = name
        peopleChanged()
    }

    override fun control(action: String, value: String) {
        val v = JSONArray("[$value]").get(0)
        val done = CompletableFuture<Unit>()
        main.post {
            try {
                val f = when (action) {
                    "lens" -> lens.setFront(v == "front").let { null }
                    "quality" -> setQuality(Quality.of(v as String)).let { null }
                    "capture" -> setCapture(v as Boolean).let { null }
                    "torch" -> setTorch(v as Boolean)
                    "motion" -> lens.watch(v as JSONObject).let { null }
                    "zoom" -> lens.setZoom((v as Number).toDouble())
                    else -> throw Refused("App Host chưa biết lệnh này")
                }
                if (f == null) done.complete(Unit)
                else f.addListener({
                    // Trả lời sau khi máy ảnh làm xong, để người xem không thấy "được rồi" khi đèn chưa sáng.
                    runCatching { f.get() }.onSuccess { done.complete(Unit) }.onFailure { done.completeExceptionally(Refused("Máy không nhận thiết lập này")) }
                }, mainExecutor())
            } catch (e: Exception) {
                done.completeExceptionally(e as? Refused ?: Refused("Máy ảnh đang lỗi").also { Log.e("HostService", action, e) })
            }
        }
        try {
            done.get(4, TimeUnit.SECONDS)
        } catch (e: ExecutionException) {
            throw e.cause as Exception
        } catch (e: TimeoutException) {
            throw Refused("Máy ảnh không trả lời")
        }
    }

    private fun setQuality(q: Quality) {
        if (heat == Heat.OK) lens.setQuality(q) // máy không nhận thì báo lỗi ngay ở đây, chưa ghi nhớ gì
        settings.quality = q
        wanted = wanted.copy(quality = q)
        if (heat != Heat.OK) throw Refused("Máy đang nóng nên tạm giữ chất lượng thấp. Đã nhớ lựa chọn này, nguội lại sẽ tự đổi.")
    }

    private fun setCapture(on: Boolean) {
        wanted = wanted.copy(capture = on, torch = false) // đóng máy ảnh là đèn tắt, mở lại không tự bật đèn
        if (on && heat == Heat.TOO_HOT) throw Refused("Máy đang quá nóng. Nguội lại sẽ tự quay tiếp.")
        drive()
    }

    private fun setTorch(on: Boolean) = when {
        on && heat != Heat.OK -> throw Refused("Máy đang nóng nên không bật đèn")
        else -> lens.setTorch(on)
    }

    // ---- pin và nhiệt độ ----

    private fun measured(h: Health) {
        val before = heat
        heat = h.heat
        update { it.copy(health = h) }
        tellHealth()
        if (heat != before) {
            Log.i("HostService", "mức nóng $before -> $heat, pin ${h.celsius} độ, bo mạch ${h.board} độ")
            if (before == Heat.OK) wanted = wanted.copy(torch = lens.torch == true)
            peopleChanged()
            follow()
        }
    }

    private fun tellHealth() {
        val text = status.value!!.health?.json() ?: return
        val h = host ?: return
        worker.execute { runCatching { h.setHealth(text) }.onFailure { Log.e("HostService", "báo pin và nhiệt độ", it) } }
    }

    private fun follow() {
        if (!opened || stopping) return
        try {
            drive()
        } catch (e: Exception) {
            Log.e("HostService", "chỉnh máy ảnh theo mức nóng", e)
            trouble("Máy ảnh đang lỗi")
        }
    }

    /** Đưa máy ảnh về đúng ý người dùng, trong mức máy đang chịu được. */
    private fun drive() {
        val p = plan(wanted, heat)
        if (!p.capture && lens.capturing) lens.pause()
        lens.setQuality(p.quality) // đang dừng thì chỉ ghi nhớ, để lúc mở lại không chạy nặng ngay
        if (p.capture && !lens.capturing) lens.resume()
        if (p.capture && lens.torch != null && lens.torch != p.torch) lens.setTorch(p.torch)
    }

    private fun mainExecutor() = java.util.concurrent.Executor { main.post(it) }

    // ---- máy ảnh gọi ra ----

    override fun frame(data: ByteArray, micros: Long) {
        host?.frame(data, micros)
        lastFrame = SystemClock.elapsedRealtime()
        if (nalTypes(data).let { 7 in it && 5 !in it }) head = data
        live?.frame(data, micros)
    }

    override fun motion(jpeg: ByteArray) {
        runCatching { host?.motion(jpeg) }.onFailure { Log.e("HostService", "lưu sự kiện", it) }
        main.post { moved?.invoke() }
    }

    override fun peek(image: Bitmap) = peek.postValue(image)

    override fun changed() {
        settings.front = lens.front
        val state = JSONObject()
            .put("lens", if (lens.front) "front" else "back").put("torch", lens.torch ?: JSONObject.NULL)
            .put("zoom", lens.zoom).put("zoom_max", lens.zoomMax).put("quality", lens.quality.id).put("capturing", lens.capturing).toString()
        val rotation = (lens.sensorTurn + settings.turn) % 360
        lens.rotation = rotation
        val h = host
        worker.execute {
            runCatching {
                h?.setRotation(rotation.toLong())
                h?.setState(state)
            }.onFailure { Log.e("HostService", "báo tình trạng", it) }
        }
        update { it.copy(capturing = lens.capturing, rotation = rotation, trouble = null) }
    }

    override fun trouble(message: String?) = onMain { update { it.copy(trouble = message) } }

    /** Báo trạm biết màn hình đang mở hay đóng. Trạm chỉ nhận lệnh này từ đây, không có đường nào từ mạng. */
    private fun openScreen() {
        val s = ScreenService.running.takeIf { ScreenService.gate.open }
        worker.execute { host?.run { if (s != null) openScreen(s) else closeScreen() } }
    }

    // ---- màn hình gọi vào ----

    /** Trạm để màn nhiều camera lấy hình máy khác qua đó; null khi chưa vào mạng. */
    val station: Host? get() = host.takeIf { !stopping && status.value!!.stage == Status.Stage.READY }

    fun needKey() = onMain { if (!stopping) lens.requestKeyframe() }

    fun turn() {
        settings.turn += 90
        changed()
    }

    private fun gallery() = if (canSaveClips() && settings.gallery) HostGallery(this, settings) else null

    /** Chủ vừa gạt công tắc tự chép vào thư viện ảnh. */
    fun galleryChanged() {
        val g = gallery()
        worker.execute { host?.run { if (g != null) openGallery(g) else closeGallery() } }
    }

    /** Chủ vừa gạt công tắc máy đã tháo pin. */
    fun batteryChanged() {
        if (status.value!!.health != null) health.again()
    }

    /** Gọi khi có gì đổi trong việc nhận người: công tắc của chủ, máy giúp, máy được giúp, mức nóng. */
    fun peopleChanged() {
        if (stopping) return
        val d = duties(settings.onlyPeople, helped, settings.helping.isNotEmpty(), heat)
        lens.onlyPeople(d.onlyPeople)
        if (d.model) people.open() else people.close()
        worker.execute { host?.run { if (d.answers) openFinder(finder) else closeFinder() } }
    }

    /** Điểm có người trong hình, từ luồng canh chuyển động của [lens]. */
    private fun person(picture: Bitmap): Float? {
        val h = host?.takeIf { helped }
        val ask = h?.let {
            { runCatching { it.askHelper(jpeg(picture)).toFloat() }.onFailure { e -> Log.i("HostService", "máy giúp không trả lời: ${e.message}") }.getOrNull() }
        }
        return advice.score(SystemClock.elapsedRealtime(), ask) { people.score(picture) }
    }

    fun peeking(on: Boolean) {
        lens.peeking = on
        if (!on) peek.value = null
    }

    fun shutdown(reason: String?) {
        if (stopping) return
        stopping = true
        lens.shutdown()
        people.close()
        health.stop()
        getSystemService(ConnectivityManager::class.java).runCatching { unregisterNetworkCallback(network) }
        update { it.copy(stage = Status.Stage.STARTING, capturing = false, health = null) }
        worker.execute {
            host?.stop() // chờ đóng xong tệp đang ghi
            host = null
            main.post {
                status.value = Status(trouble = reason)
                stopSelf()
            }
        }
    }

    override fun onDestroy() {
        if (wake?.isHeld == true) wake?.release()
        if (wifi?.isHeld == true) wifi?.release()
        running = null
        peek.value = null
        helper.value = ""
        if (!stopping) shutdown(null)
        worker.shutdown()
        super.onDestroy()
    }

    // ----

    private fun onMain(work: () -> Unit) {
        main.post(work)
    }

    private fun update(change: (Status) -> Status) {
        val s = change(status.value!!)
        if (s == status.value) return
        status.value = s
        val text = describe(s)
        if (stopping || text == noted) return
        noted = text
        getSystemService(NotificationManager::class.java).notify(NOTE, note(text))
    }

    private fun describe(s: Status) = s.trouble ?: when (s.stage) {
        Status.Stage.OFF, Status.Stage.STARTING -> "Đang khởi động"
        Status.Stage.LOGIN -> "Cần đăng nhập Tailscale"
        Status.Stage.READY -> s.health?.let(::describe) ?: if (s.capturing) "Đang quay và lưu hình" else "Đang tạm dừng quay"
    }

    private fun note(text: String): Notification {
        val open = PendingIntent.getActivity(this, 0, Intent(this, HostActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val stop = PendingIntent.getService(this, 1, Intent(this, HostService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.ic_note).setContentTitle("Camera Host").setContentText(text)
            .setContentIntent(open).setOngoing(true).addAction(Notification.Action.Builder(null, "Dừng quay", stop).build()).build()
    }
}

/** Máy đang tự làm gì vì nóng; null khi mọi thứ bình thường. */
fun describe(h: Health): String? {
    val at = (h.celsius?.let { ", pin ${it.roundToInt()} °C" } ?: h.board?.let { ", ${it.roundToInt()} °C" }).orEmpty()
    return when (h.heat) {
        Heat.OK -> null
        Heat.HOT -> "Máy đang nóng$at. Tạm giảm chất lượng và tắt đèn cho nguội."
        Heat.TOO_HOT -> "Máy quá nóng$at. Tạm dừng quay, nguội lại sẽ tự quay tiếp."
    }
}
