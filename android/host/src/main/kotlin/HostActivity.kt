package ai.bizino.camera.host

import ai.bizino.camera.host.Status.Stage
import ai.bizino.camera.host.Wall.Companion.OWN
import ai.bizino.camera.host.databinding.HostBinding
import android.content.Intent
import android.os.Bundle
import android.os.SystemClock
import android.view.Display
import android.view.MotionEvent
import android.view.Surface
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.isInvisible
import androidx.core.view.isVisible
import androidx.core.view.updatePadding
import java.time.ZoneId

/** Màn xem: chỉ có hình, của máy này và của những máy đã thêm. Mọi thứ phải chỉnh nằm ở SetupActivity. */
class HostActivity : ComponentActivity(), RemoteTile.Out {
    private companion object {
        /** Lúc bắt đầu mất từng máy. Nằm ngoài màn hình, vì đóng mở màn xem không làm máy kia có lại. */
        val lostSince = HashMap<String, Long>()
    }

    private lateinit var ui: HostBinding
    private lateinit var settings: Settings
    private lateinit var wall: Wall
    private lateinit var own: TileView
    private val camera = StartCamera(this)
    private val tiles = LinkedHashMap<String, TileView>() // theo địa chỉ, máy này đứng đầu
    private val remotes = HashMap<String, RemoteTile>()
    private var service: HostService? = null // dịch vụ mà remotes đang đi qua
    private var cameras = emptyList<WallCamera>()
    private var surface: Surface? = null
    private var live: LivePicture? = null
    private var broken = false
    private var hiding = false
    private var shown = false
    private val hide = Runnable { hiding = false; ui.bar.isVisible = false }
    private val watch = object : Runnable {
        override fun run() {
            draw(HostService.status.value!!)
            ui.root.postDelayed(this, 1000)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        settings = Settings(this)
        ui = HostBinding.inflate(layoutInflater)
        setContentView(ui.root)
        val pad = ui.bar.paddingTop
        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { _, w ->
            val i = w.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout())
            ui.bar.updatePadding(top = pad + i.top)
            w
        }
        wall = Wall(emptyList()).apply { even = settings.evenWall }
        own = addTile(OWN)
        own.drawFrom { s ->
            surface = s
            if (s == null) stopPlaying() else play()
        }
        ui.setup.setOnClickListener { openSetup() }
        ui.layout.setOnClickListener { setEven(!wall.even) }
        ui.go.setOnClickListener { if (HostService.status.value!!.stage == Stage.LOGIN) openSetup() else camera.go() }
        HostService.status.observe(this, ::draw)
    }

    override fun onStart() {
        super.onStart()
        shown = true
        loadCameras()
        HostService.moved = { moved(OWN) }
        play()
        watch.run()
        showBar()
    }

    override fun onStop() {
        shown = false
        HostService.moved = null
        ui.root.removeCallbacks(watch)
        ui.root.removeCallbacks(hide)
        stopPlaying()
        closeRemotes() // không ai nhìn thì không lấy hình, đỡ nóng máy và đỡ tốn mạng
        super.onStop()
    }

    private fun openSetup() = startActivity(Intent(this, SetupActivity::class.java).putExtras(intent))

    // ---- thanh trên cùng: tự ẩn để khỏi che hình, chạm hoặc rê chuột là hiện lại ----

    override fun dispatchTouchEvent(e: MotionEvent): Boolean {
        showBar()
        return super.dispatchTouchEvent(e)
    }

    override fun dispatchGenericMotionEvent(e: MotionEvent): Boolean {
        showBar()
        return super.dispatchGenericMotionEvent(e)
    }

    override fun onUserInteraction() = showBar()

    private fun showBar() {
        ui.bar.isVisible = true
        ui.root.removeCallbacks(hide)
        hiding = calm(HostService.status.value!!)
        if (hiding) ui.root.postDelayed(hide, 4000)
    }

    /** Máy này đang có hình và không có gì phải báo. Máy khác hỏng thì ô của nó tự nói. */
    private fun calm(s: Status) = s.stage == Stage.READY && s.capturing && problem(s) == null

    private fun problem(s: Status): String? = s.trouble
        ?: "Máy ảnh không gửi hình mới. Vào Cấu hình, dừng quay rồi quay lại.".takeIf { stalled(s) }
        ?: "Máy này không hiện được hình tại chỗ, nhưng vẫn đang quay.".takeIf { broken }
        ?: s.health?.let(::describe)

    private fun stalled(s: Status): Boolean {
        val last = HostService.running?.lastFrame ?: 0
        return s.stage == Stage.READY && s.capturing && last > 0 && SystemClock.elapsedRealtime() - last > 5000
    }

    private fun draw(s: Status) {
        val ready = s.stage == Stage.READY
        openRemotes()
        ui.wall.isInvisible = !ready
        ui.message.isVisible = !ready
        ui.title.text = when (s.stage) {
            Stage.OFF -> "Camera đang tắt"
            Stage.STARTING -> "Đang khởi động"
            Stage.LOGIN -> "Cần đăng nhập Tailscale"
            Stage.READY -> ""
        }
        val problem = problem(s)
        ui.line.text = problem ?: when {
            s.stage == Stage.LOGIN -> "Chỉ làm một lần, trong phần Cấu hình."
            s.stage == Stage.OFF && cameras.isNotEmpty() -> "Bật lên thì mới xem được những máy khác."
            else -> ""
        }
        ui.line.isVisible = ui.line.text.isNotEmpty()
        ui.go.isVisible = s.stage == Stage.OFF || s.stage == Stage.LOGIN
        ui.go.text = if (s.stage == Stage.OFF) "Bắt đầu quay" else "Mở cấu hình"
        ui.name.text = settings.name
        val state = when {
            !ready -> ui.title.text.toString()
            problem != null -> problem
            !s.capturing -> "Đang tạm dừng quay"
            else -> "Đang quay"
        }
        if (ui.state.text.toString() != state) ui.state.text = state // đặt lại chữ cũ thì trình đọc màn hình đọc lại mãi
        ui.layout.isVisible = ready && cameras.isNotEmpty()
        ui.layout.text = if (wall.even) "Một hình lớn" else "Lưới đều"
        if (!calm(s) || ui.bar.isVisible && !hiding) showBar()
        // Màn ngoài (DeX) là màn theo dõi nên để sáng. Màn của điện thoại thì cứ tắt như thường cho đỡ nóng.
        @Suppress("DEPRECATION") val outside = windowManager.defaultDisplay.displayId != Display.DEFAULT_DISPLAY
        val stay = ready && outside && (s.capturing || cameras.isNotEmpty())
        if (stay) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON) else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        own.turnTo(s.rotation)
        drawWall(s)
    }

    // ---- các ô ----

    private fun drawWall(s: Status) {
        val now = SystemClock.elapsedRealtime()
        val moving = wall.moving(now)
        val named = cameras.isNotEmpty()
        val state = when {
            !s.capturing -> "paused"
            stalled(s) -> "no_picture"
            else -> "live"
        }
        own.show(settings.name, tileText(state, 0, 0, ZoneId.systemDefault()), tileShowsPicture(state) && !broken, OWN in moving, named)
        for (c in cameras) {
            val r = remotes[c.url]
            val state = r?.state ?: "connecting"
            val text = tileText(state, lostSince[c.url] ?: System.currentTimeMillis(), System.currentTimeMillis(), ZoneId.systemDefault())
                ?: "Máy này không mở được thêm hình".takeIf { r?.broken == true }
            tiles[c.url]?.show(c.name, text, tileShowsPicture(state) && text == null, c.url in moving, named)
        }
        ui.wall.arrange(if (wall.even) null else tiles[wall.big(now)])
    }

    private fun redraw() = drawWall(HostService.status.value!!)

    private fun setEven(on: Boolean) {
        wall.even = on
        settings.evenWall = on
        draw(HostService.status.value!!)
    }

    private fun addTile(key: String) = TileView(this).also { v ->
        tiles[key] = v
        ui.wall.addView(v)
        v.isFocusable = true
        v.setOnClickListener {
            if (cameras.isEmpty()) return@setOnClickListener
            wall.pick(key, SystemClock.elapsedRealtime())
            setEven(false)
        }
    }

    private fun loadCameras() {
        cameras = settings.cameras
        val keep = cameras.map { it.url }
        for (url in tiles.keys - OWN - keep.toSet()) ui.wall.removeView(tiles.remove(url))
        for (url in keep) if (url !in tiles) addTile(url)
        lostSince.keys.retainAll(keep.toSet())
        wall.set(keep)
    }

    /** Hình máy khác đi qua trạm của máy này, nên trạm khởi động lại thì phải nối lại từ đầu. */
    private fun openRemotes() {
        val now = HostService.running?.takeIf { shown && it.station != null }
        if (now === service) return
        closeRemotes()
        val station = now?.station ?: return
        service = now
        for (c in cameras) remotes[c.url] = RemoteTile(c.url, tiles[c.url]!!, this).also { it.open(station) }
    }

    private fun closeRemotes() {
        remotes.values.forEach { it.close() }
        remotes.clear()
        service = null
    }

    override fun named(url: String, name: String) {
        if (cameras.none { it.url == url && it.name != name }) return
        cameras = cameras.map { if (it.url == url) it.copy(name = name) else it }
        settings.cameras = cameras
        redraw()
    }

    override fun changed(url: String, state: String) {
        if (state == "lost") {
            lostSince.getOrPut(url) { System.currentTimeMillis() }
            wall.gone(url)
        } else if (state != "connecting") lostSince.remove(url)
        redraw()
    }

    override fun moved(url: String) {
        wall.motion(url, SystemClock.elapsedRealtime())
        redraw()
    }

    // ---- hình của máy này ----

    private fun play() {
        val s = surface ?: return
        if (live != null || !shown) return
        broken = false
        live = LivePicture(s, { HostService.running?.needKey() }, { runOnUiThread { own.pictureSize(it) } }, { runOnUiThread { broken = true } })
        HostService.live = live
    }

    private fun stopPlaying() {
        if (HostService.live === live) HostService.live = null
        live?.release()
        live = null
    }
}
