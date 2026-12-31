package ai.bizino.camera.remote

import ai.bizino.camera.common.canSaveClips
import android.app.AlarmManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.app.TaskStackBuilder
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities.NET_CAPABILITY_INTERNET
import android.net.NetworkCapabilities.NET_CAPABILITY_VALIDATED
import android.net.NetworkCapabilities.TRANSPORT_VPN
import android.net.NetworkCapabilities.TRANSPORT_WIFI
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.lifecycle.LiveData
import androidx.lifecycle.MutableLiveData
import java.io.ByteArrayOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.text.DateFormat
import java.time.Instant
import java.time.ZoneId
import java.util.Date
import kotlin.math.roundToInt
import org.json.JSONObject

/**
 * Nghe tin chuyển động và trục trặc từ các Host đã bật báo. Tin đi thẳng từ Host sang đây trong Tailscale, không nhờ
 * Google chuyển, nên app phải tự giữ kết nối và hệ thống bắt hiện một dòng thông báo thường trực.
 */
class AlertService : Service() {
    companion object {
        private const val WATCHING = "watching"
        private const val MOTION = "motion"
        private const val TROUBLE = "trouble"
        /** Đứng sau địa chỉ Host trong nhãn của thông báo trục trặc; mã camera của Tailscale không có dấu này. */
        private const val TROUBLE_MARK = "|!"
        private const val NOTE = 1
        private const val COUNT = "count"
        private const val CHECK_EVERY = 10 * 60_000L
        private const val MAX_PICTURE = 2 shl 20 // Host không nhận ảnh lớn hơn mức này

        private val links = MutableLiveData<Map<String, Link>>(emptyMap())
        /** Tình trạng từng Host đang theo dõi, theo địa chỉ. */
        val state: LiveData<Map<String, Link>> get() = links

        private var running: AlertService? = null // chỉ đụng tới trên luồng giao diện

        /**
         * Gọi mỗi khi danh sách Host cần báo có thể đã đổi, và mỗi lần hệ thống đánh thức để kiểm tra.
         * Đang chạy thì gọi thẳng: Android không cho app ở nền bật dịch vụ, kể cả khi dịch vụ đó đang chạy sẵn.
         */
        fun sync(context: Context) {
            val i = Intent(context, AlertService::class.java)
            if (Hosts(context).all().none { it.alerts }) context.stopService(i)
            else if (running != null) running!!.refresh()
            else runCatching { context.startForegroundService(i) }.onFailure { Log.w("bao", "chưa bật được dịch vụ báo", it) }
        }

        fun clear(context: Context, url: String) = clear(context.getSystemService(NotificationManager::class.java), "$url|")

        private fun clear(m: NotificationManager, start: String, keep: Set<String> = emptySet()) =
            m.activeNotifications.filter { it.tag?.startsWith(start) == true && it.tag !in keep }.forEach { m.cancel(it.tag, it.id) }
    }

    /** Khởi động máy, cập nhật app, hoặc tới giờ kiểm tra trong lúc máy ngủ. */
    class Wake : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) = sync(context)
    }

    private lateinit var hosts: Hosts
    private lateinit var notes: NotificationManager
    private lateinit var wake: PowerManager.WakeLock
    private lateinit var power: PowerManager
    private lateinit var net: ConnectivityManager
    private val ringer = Ringer()
    private val watches = HashMap<String, Watch>()
    private var saver: ClipSaver? = null

    private val network = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = nudge()
    }

    override fun onBind(intent: Intent?) = null

    override fun onCreate() {
        super.onCreate()
        running = this
        hosts = Hosts(this)
        notes = getSystemService(NotificationManager::class.java)
        notes.createNotificationChannel(NotificationChannel(WATCHING, "Đang theo dõi camera", NotificationManager.IMPORTANCE_LOW))
        notes.createNotificationChannel(NotificationChannel(MOTION, "Có chuyển động", NotificationManager.IMPORTANCE_HIGH))
        notes.createNotificationChannel(NotificationChannel(TROUBLE, "Camera có trục trặc", NotificationManager.IMPORTANCE_HIGH))
        power = getSystemService(PowerManager::class.java)
        wake = power.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "camera:bao")
        net = getSystemService(ConnectivityManager::class.java)
        net.registerDefaultNetworkCallback(network)
        if (canSaveClips()) saver = ClipSaver(this, ::skipSaving).also { it.start() }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val type = if (Build.VERSION.SDK_INT >= 29) ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE else 0
        ServiceCompat.startForeground(this, NOTE, watching(), type)
        return if (refresh()) START_STICKY else START_NOT_STICKY
    }

    /** Trả về false khi không còn Host nào cần báo. */
    private fun refresh(): Boolean {
        val want = hosts.all().filter { it.alerts }.associateBy { it.url }
        synchronized(watches) {
            for (url in watches.keys - want.keys) {
                watches.remove(url)?.stop()
                clear(notes, url + TROUBLE_MARK) // thôi theo dõi thì không còn ai gỡ giúp
            }
            for (h in want.values) if (h.url !in watches) watches[h.url] = Watch(h, hosts, Ear(h.url)).also { it.start() }
        }
        if (want.isEmpty()) {
            stopSelf()
            return false
        }
        report()
        nudge()
        checkLater()
        return true
    }

    override fun onDestroy() {
        running = null
        net.unregisterNetworkCallback(network)
        getSystemService(AlarmManager::class.java).cancel(checkIntent())
        synchronized(watches) {
            watches.values.forEach { it.stop() }
            watches.clear()
        }
        if (canSaveClips()) saver?.stop()
        links.postValue(emptyMap())
        super.onDestroy()
    }

    private fun nudge() {
        synchronized(watches) { watches.values.forEach { it.nudge() } }
        if (canSaveClips()) saver?.nudge()
    }

    /** Máy ngủ thì đồng hồ chờ nối lại cũng đứng, nên nhờ hệ thống đánh thức định kỳ để kiểm đường báo. */
    private fun checkLater() = getSystemService(AlarmManager::class.java)
        .setAndAllowWhileIdle(AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + CHECK_EVERY, checkIntent())

    private fun checkIntent() = PendingIntent.getBroadcast(this, 0, Intent(this, Wake::class.java), PendingIntent.FLAG_IMMUTABLE)

    // ---- dòng thông báo thường trực ----

    private fun report() {
        links.postValue(synchronized(watches) { watches.mapValues { it.value.link } })
        notes.notify(NOTE, watching())
    }

    private fun watching(): Notification {
        val all = synchronized(watches) { watches.values.map { (hosts.name(it.host.url) ?: it.host.name) to it.link } }
        val timed = hosts.all().any { it.alerts && it.schedule != null }
        val bad = all.filter { it.second != Link.WATCHING }
        val text = when {
            all.isEmpty() || bad.any { it.second == Link.CONNECTING } -> "Đang nối tới Host"
            bad.isEmpty() -> "Có chuyển động${if (timed) " trong giờ đã đặt" else ""} hoặc trục trặc là báo: ${all.joinToString { it.first }}"
            else -> bad.joinToString { "${it.first}: ${describe(it.second)}" }
        }
        val open = PendingIntent.getActivity(this, 0, Intent(this, HostsActivity::class.java).putExtra(HostsActivity.LIST, true), PendingIntent.FLAG_IMMUTABLE)
        return NotificationCompat.Builder(this, WATCHING).setSmallIcon(R.drawable.ic_note).setContentTitle(if (bad.isEmpty()) "Đang theo dõi camera" else "Chưa theo dõi được camera")
            .setContentText(text).setStyle(NotificationCompat.BigTextStyle().bigText(text)).setContentIntent(open).setOngoing(true).setShowWhen(false).build()
    }

    // ---- tự lưu hình ----

    private fun skipSaving(url: String): Got? {
        val saving = hosts.saving(url)
        if (saving == Saving.OFF) return Got.NOTHING
        // Host đang mất liên lạc thì gọi cũng chỉ tốn pin; đường báo tự dò và nối lại giúp.
        val reachable = synchronized(watches) { watches[url]?.link } == Link.WATCHING
        return if (reachable && saving.allows(realNetwork(TRANSPORT_WIFI))) null else Got.PART
    }

    /** Tailscale là một VPN nên lúc nào cũng tỏ ra có mạng; phải nhìn mạng thật nằm dưới nó. */
    private fun realNetwork(transport: Int? = null) = net.run {
        @Suppress("DEPRECATION")
        allNetworks.any { n ->
            getNetworkCapabilities(n)?.run {
                !hasTransport(TRANSPORT_VPN) && (transport == null || hasTransport(transport)) && hasCapability(NET_CAPABILITY_INTERNET) && hasCapability(NET_CAPABILITY_VALIDATED)
            } == true
        }
    }

    private fun <T> awake(work: () -> T): T {
        wake.acquire(30_000)
        try {
            return work()
        } finally {
            if (wake.isHeld) wake.release()
        }
    }

    /** Tai nghe của một Host. */
    private inner class Ear(private val url: String) : Watch.Out {
        private val problems = Problems()
        private val sure = power.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "camera:chac").apply { setReferenceCounted(false) }
        private val lostTag = "$url${TROUBLE_MARK}lost"
        private val backTag = "$url${TROUBLE_MARK}back"

        override fun changed() = report()

        override fun arrived(batch: List<AlertMessage>) = awake {
            // Tin ngoài giờ coi như đã nhận: vào giờ báo thì không dội lại những chuyện đã qua.
            val schedule = hosts.schedule(url)
            val zone = ZoneId.systemDefault()
            val motions = batch.mapNotNull { m -> runCatching { Motion(m) }.onFailure { Log.w("bao", "bỏ qua tin hỏng", it) }.getOrNull() }
                .filter { schedule?.covers(it.at, zone) ?: true }
            // Lưu trước, báo sau: lấy ảnh cho thông báo có thể mất vài giây, mà máy camera có thể đang bị lấy đi.
            if (canSaveClips() && hosts.saving(url) != Saving.OFF) saver?.add(motions.map { Clip(url, it.cameraId, it.camera, it.at) })
            motions.groupBy { it.cameraId }.values.forEach { show(url, it) }
        }

        override fun online() = realNetwork()

        override fun confirming(on: Boolean) {
            if (on && !sure.isHeld) sure.acquire(5 * 60_000L)
            else if (!on && sure.isHeld) sure.release()
        }

        override fun lost(heardAt: Long?) = awake {
            if (shown(lostTag)) return@awake // dịch vụ vừa bị dựng lại mà vẫn chưa nối được: người dùng đã biết
            val vpn = net.getNetworkCapabilities(net.activeNetwork)?.hasTransport(TRANSPORT_VPN) == true
            val from = if (heardAt == null) "Chưa liên lạc được lần nào từ lúc app chạy." else "Mất liên lạc từ ${clock(heardAt)}."
            val why = if (vpn) "Máy đó có thể mất điện, mất mạng hoặc app Host đã tắt." else "Tailscale trên điện thoại này đang tắt. Bật lại để biết camera còn chạy không."
            notes.cancel(backTag, NOTE)
            trouble(lostTag, "Mất camera ${name()}", "$from $why", true, listIntent(lostTag))
        }

        override fun back(gone: Long?) {
            notes.cancel(lostTag, NOTE) // kể cả thông báo còn sót từ lần chạy trước của dịch vụ
            if (gone != null) trouble(backTag, "Camera ${name()} đã trở lại", "Mất liên lạc ${span(gone)}.", false, viewIntent(backTag))
        }

        override fun status(json: String) = awake {
            val list = runCatching { JSONObject(json).getJSONArray("problems").let { a -> List(a.length()) { Trouble(a.getJSONObject(it)) } } }
                .onFailure { Log.w("bao", "bỏ qua tình trạng hỏng", it) }.getOrNull() ?: return@awake
            val change = problems.update(list.map { it.problem })
            // Dò cả thông báo còn sót từ lần chạy trước, không chỉ những cái change.over biết.
            clear(notes, url + TROUBLE_MARK, list.mapTo(hashSetOf(backTag)) { tag(it.problem) })
            for (t in list) {
                val loud = t.problem in change.ring
                if (!loud && t.problem !in change.quiet || shown(tag(t.problem))) continue
                trouble(tag(t.problem), t.title(), t.text(), loud, viewIntent(tag(t.problem)))
            }
        }

        private fun name() = hosts.name(url) ?: "đã lưu"
        private fun tag(p: Problem) = "$url$TROUBLE_MARK${p.cameraId}|${p.kind}"
        private fun shown(tag: String) = notes.activeNotifications.any { it.tag == tag }
        private fun viewIntent(tag: String) = open(tag, Intent(this@AlertService, ViewerActivity::class.java).putExtra(ViewerActivity.HOST, url))
        private fun listIntent(tag: String) = open(tag, null)
    }

    // ---- trục trặc ----

    private class Trouble(o: JSONObject) {
        val problem = Problem(o.getString("camera_id"), o.optString("camera").ifEmpty { "camera" }, o.getString("kind"))
        private val since = Instant.parse(o.getString("since")).toEpochMilli()
        private val battery = o.optInt("battery")
        private val celsius = o.optDouble("temperature", 0.0)

        fun title() = when (problem.kind) {
            "no_picture" -> "${problem.camera} không có hình"
            "hot" -> "${problem.camera} đang nóng"
            "too_hot" -> "${problem.camera} quá nóng, đã dừng quay"
            "unplugged" -> "${problem.camera} mất nguồn sạc"
            else -> "${problem.camera} sắp hết pin"
        }

        fun text(): String {
            val heat = if (celsius == 0.0) "" else "Pin ${celsius.roundToInt()} °C. "
            return when (problem.kind) {
                "no_picture" -> "Không nhận được hình từ ${clock(since)}. Máy quay có thể mất mạng, đã tắt hoặc lỗi máy ảnh."
                "hot" -> "${heat}Máy đã tự giảm chất lượng và tắt đèn. Nên để chỗ thoáng, tránh nắng."
                "too_hot" -> "${heat}Đang không ghi hình. Nguội lại máy sẽ tự quay tiếp."
                "unplugged" -> "Từ ${clock(since)}, pin còn $battery%. Có thể mất điện hoặc tuột dây sạc."
                else -> "Pin còn $battery%. Cắm sạc để camera không tắt."
            }
        }
    }

    private fun trouble(tag: String, title: String, text: String, loud: Boolean, open: PendingIntent) = notes.notify(tag, NOTE,
        NotificationCompat.Builder(this, TROUBLE).setSmallIcon(R.drawable.ic_note).setContentTitle(title).setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text)).setContentIntent(open).setAutoCancel(true).setShowWhen(true)
            .setCategory(NotificationCompat.CATEGORY_ALARM).setVisibility(NotificationCompat.VISIBILITY_PRIVATE).setSilent(!loud).build())

    /** Mở danh sách camera, rồi tới [view] nếu có; bấm quay lại thì về danh sách. */
    private fun open(tag: String, view: Intent?): PendingIntent =
        TaskStackBuilder.create(this).addNextIntent(Intent(this, HostsActivity::class.java).putExtra(HostsActivity.LIST, true)).apply { view?.let(::addNextIntent) }
            .getPendingIntent(tag.hashCode(), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)

    // ---- tin chuyển động ----

    private class Motion(m: AlertMessage) {
        private val o = JSONObject(m.data)
        val id = m.id
        val cameraId: String = o.getString("camera_id")
        val camera: String = o.optString("camera").ifEmpty { "camera" }
        val at: Long = Instant.parse(o.getString("at")).toEpochMilli()
    }

    /** Mỗi camera một thông báo: có thêm chuyển động thì cập nhật chính nó, không xếp thành một chồng dài. */
    private fun show(url: String, motions: List<Motion>) {
        val m = motions.last()
        val tag = "$url|${m.cameraId}"
        val unread = notes.activeNotifications.firstOrNull { it.tag == tag }?.notification?.extras?.getInt(COUNT) ?: 0
        val count = unread + motions.size
        val time = clock(m.at)
        val page = Uri.Builder().path("/xem-lai").appendQueryParameter("camera", m.cameraId).appendQueryParameter("at", m.at.toString()).build().toString()
        val view = Intent(this, ViewerActivity::class.java).putExtra(ViewerActivity.HOST, url).putExtra(ViewerActivity.PAGE, page)
        val b = NotificationCompat.Builder(this, MOTION).setSmallIcon(R.drawable.ic_note).setContentTitle("Có chuyển động ở ${m.camera}")
            .setContentText(if (count > 1) "$count lần, gần nhất lúc $time" else "Lúc $time. Bấm để xem lại.")
            .setWhen(m.at).setShowWhen(true).setContentIntent(open(tag, view)).setAutoCancel(true).setCategory(NotificationCompat.CATEGORY_ALARM)
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE).setSilent(!ringer.rings(tag, SystemClock.elapsedRealtime()))
        b.extras.putInt(COUNT, count)
        picture(url, m.id)?.let { b.setLargeIcon(it).setStyle(NotificationCompat.BigPictureStyle().bigPicture(it).bigLargeIcon(null as Bitmap?)) }
        notes.notify(tag, NOTE, b.build())
    }

    /** Không lấy được ảnh thì vẫn báo: biết có chuyển động quan trọng hơn thấy hình ngay. */
    private fun picture(url: String, id: String): Bitmap? = runCatching {
        val c = URL("$url/api/events/${Uri.encode(id)}/snapshot").openConnection() as HttpURLConnection
        c.connectTimeout = 5_000
        c.readTimeout = 5_000
        c.instanceFollowRedirects = false
        try {
            if (c.responseCode != 200) return null
            // Host gửi theo từng khúc, không báo trước độ dài, nên phải tự chặn khi đọc quá mức.
            val b = ByteArrayOutputStream()
            val part = ByteArray(16 shl 10)
            while (true) {
                val n = c.inputStream.read(part)
                if (n < 0) break
                b.write(part, 0, n)
                if (b.size() > MAX_PICTURE) return null
            }
            BitmapFactory.decodeByteArray(b.toByteArray(), 0, b.size())
        } finally {
            c.disconnect()
        }
    }.getOrNull()
}

private fun clock(at: Long) = DateFormat.getTimeInstance(DateFormat.SHORT).format(Date(at))

private fun span(ms: Long): String {
    val minutes = (ms / 60_000).coerceAtLeast(1)
    return if (minutes < 60) "$minutes phút" else "${minutes / 60} giờ ${minutes % 60} phút"
}

fun describe(link: Link) = when (link) {
    Link.CONNECTING -> "Đang nối tới Host"
    Link.WATCHING -> "Đang theo dõi"
    Link.LOST -> "Mất kết nối, đang tự thử lại"
    Link.REFUSED -> "Host không cho máy này xem"
    Link.OLD_HOST -> "App Host là bản cũ, cần cập nhật"
}
