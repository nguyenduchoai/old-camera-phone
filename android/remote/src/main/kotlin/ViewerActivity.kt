package ai.bizino.camera.remote

import ai.bizino.camera.remote.databinding.ViewerBinding
import android.annotation.SuppressLint
import android.app.DownloadManager
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.os.Environment
import android.view.View
import android.view.WindowManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.core.view.isVisible
import androidx.core.view.updatePadding
import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.Executors

/**
 * Xem một Host. Giao diện xem do chính Host gửi sang nên luôn khớp với bản của Host;
 * phần này lo những việc trình duyệt không làm được: báo rõ vì sao không nối được, toàn màn hình.
 */
class ViewerActivity : ComponentActivity() {
    companion object {
        const val HOST = "host"
        const val INVITE = "invite"
        /** Đường dẫn bên trong Host cần mở thay cho trang xem trực tiếp. */
        const val PAGE = "page"
        private const val TAILSCALE = "com.tailscale.ipn"
    }

    private lateinit var ui: ViewerBinding
    private lateinit var base: Uri
    private lateinit var hosts: Hosts
    private var invite: String? = null
    private val worker = Executors.newSingleThreadExecutor()
    private var leaveFull: WebChromeClient.CustomViewCallback? = null
    private var showing = false

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        hosts = Hosts(this)
        base = Uri.parse(intent.getStringExtra(HOST)!!)
        invite = intent.getStringExtra(INVITE)
        ui = ViewerBinding.inflate(layoutInflater)
        setContentView(ui.root)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        ViewCompat.setOnApplyWindowInsetsListener(ui.root) { _, w ->
            val i = w.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime())
            for (v in listOf(ui.web, ui.panel)) (v.layoutParams as android.widget.FrameLayout.LayoutParams).run {
                setMargins(i.left, i.top, i.right, i.bottom)
                v.layoutParams = this
            }
            WindowInsetsCompat.CONSUMED
        }
        ui.web.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true // nhớ góc xoay và camera đang xem
            mediaPlaybackRequiresUserGesture = false
            allowFileAccess = false
            allowContentAccess = false
        }
        ui.web.setBackgroundColor(getColor(ai.bizino.camera.common.R.color.bg))
        ui.web.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(v: WebView, r: WebResourceRequest) = r.url.scheme != base.scheme || r.url.authority != base.authority

            override fun onPageFinished(v: WebView, url: String) {
                if (showing) {
                    ui.web.isVisible = true
                    ui.panel.isVisible = false
                }
            }

            override fun onReceivedError(v: WebView, r: WebResourceRequest, e: WebResourceError) {
                if (r.isForMainFrame) unreachable()
            }
        }
        ui.web.setDownloadListener { url, _, _, type, _ -> download(Uri.parse(url), type) }
        ui.web.webChromeClient = object : WebChromeClient() {
            override fun onShowCustomView(v: View, back: CustomViewCallback) = enterFull(v, back)
            override fun onHideCustomView() = exitFull()
        }
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                when {
                    leaveFull != null -> leaveFull?.onCustomViewHidden()
                    showing && ui.web.canGoBack() -> ui.web.goBack()
                    else -> finish()
                }
            }
        })
        ui.retry.setOnClickListener { connect() }
        ui.tailscale.setOnClickListener { openTailscale() }
        connect()
    }

    /** Hỏi Host trước khi mở trang: WebView tự chờ rất lâu và chỉ hiện trang lỗi tiếng Anh. */
    private fun connect() {
        showing = false
        ui.web.visibility = View.INVISIBLE
        ui.panel.isVisible = true
        ui.title.text = "Đang nối tới Host"
        ui.line.text = ""
        ui.tailscale.isVisible = false
        ui.retry.isVisible = false
        worker.execute {
            val answer = runCatching { enter() }
            runOnUiThread {
                if (isDestroyed) return@runOnUiThread
                val (code, body) = answer.getOrNull() ?: return@runOnUiThread unreachable()
                when (code) {
                    200 -> {
                        keepName(body)
                        showing = true
                        ui.web.loadUrl("$base${intent.getStringExtra(PAGE) ?: "/"}")
                    }
                    403 -> if (invite != null) problem("Mã mời không dùng được", "Mỗi mã chỉ dùng một lần và hết hạn sau vài phút. Nhờ chủ camera gửi mã mới.")
                    else problem("Host từ chối máy này", "Điện thoại này đang dùng tài khoản Tailscale khác với Host. Mở Tailscale, chuyển sang đúng tài khoản ghi trên màn hình Host. Nếu là camera của người khác thì nhờ chủ gửi mã mời.")
                    else -> problem("Host đang gặp lỗi", "Host trả mã lỗi $code. Mở app Camera Host trên điện thoại cũ để xem.")
                }
            }
        }
    }

    /** Chỉ đổi mã khi Host chưa cho xem: chủ quét thử mã của mình thì không làm mất mã. */
    private fun enter(): Pair<Int, String> {
        val first = ask("/api/cameras")
        if (first.first != 403 || invite == null) return first
        val joined = ask("/api/join", JSONObject().put("code", invite).toString())
        return if (joined.first == 200) ask("/api/cameras") else joined
    }

    private fun ask(path: String, body: String? = null): Pair<Int, String> {
        val c = URL("$base$path").openConnection() as HttpURLConnection
        c.connectTimeout = 8000
        c.readTimeout = 8000
        c.instanceFollowRedirects = false
        try {
            if (body != null) {
                c.requestMethod = "POST"
                c.doOutput = true
                c.outputStream.use { it.write(body.toByteArray()) }
            }
            val code = c.responseCode
            return code to (if (code == 200) c.inputStream.bufferedReader().readText() else "")
        } finally {
            c.disconnect()
        }
    }

    private fun keepName(cameras: String) = runCatching {
        val a = JSONArray(cameras)
        for (i in 0 until a.length()) if (a.getJSONObject(i).getString("id") == "host") hosts.rename(base.toString(), a.getJSONObject(i).getString("name"))
    }

    /** Giao cho hệ thống tải, để rời app giữa chừng thì đoạn dài vẫn về đủ. Tên tệp trang gửi kèm sau dấu #. */
    private fun download(link: Uri, type: String) {
        if (link.scheme != base.scheme || link.authority != base.authority) return
        val name = link.fragment?.replace(Regex("""[\\/:*?"<>|\p{Cc}]"""), " ")?.trim(' ', '.').orEmpty().ifEmpty { "Camera.mp4" }
        val line = runCatching {
            getSystemService(DownloadManager::class.java).enqueue(DownloadManager.Request(link.buildUpon().fragment(null).build()).setTitle(name).setMimeType(type)
                .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED).setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, name))
        }.fold({ "Đang lưu vào thư mục Tải xuống" }, { "Chưa lưu được. Android 9 trở xuống thì mở trang này bằng Chrome để lưu." })
        Toast.makeText(this, line, Toast.LENGTH_LONG).show()
    }

    private fun installed() = packageManager.getLaunchIntentForPackage(TAILSCALE)

    private fun unreachable() {
        if (installed() == null) problem("Chưa cài Tailscale", "Cài app Tailscale trên điện thoại này và đăng nhập đúng tài khoản ghi trên màn hình Host. Chỉ làm một lần.")
        else problem("Không nối được tới Host", "Kiểm tra Tailscale trên điện thoại này đang bật, và app Camera Host trên điện thoại cũ đang quay.")
    }

    private fun problem(title: String, line: String) {
        showing = false
        ui.web.visibility = View.INVISIBLE
        ui.panel.isVisible = true
        ui.title.text = title
        ui.line.text = line
        ui.tailscale.isVisible = true
        ui.tailscale.text = if (installed() == null) "Cài Tailscale" else "Mở Tailscale"
        ui.retry.isVisible = true
    }

    private fun openTailscale() {
        val store = Intent(Intent.ACTION_VIEW, Uri.parse("https://play.google.com/store/apps/details?id=$TAILSCALE"))
        runCatching { startActivity(installed() ?: store) }
    }

    private fun enterFull(v: View, back: WebChromeClient.CustomViewCallback) {
        leaveFull = back
        ui.full.addView(v)
        ui.full.isVisible = true
        WindowCompat.getInsetsController(window, ui.root).run {
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            hide(WindowInsetsCompat.Type.systemBars())
        }
    }

    private fun exitFull() {
        leaveFull = null
        ui.full.removeAllViews()
        ui.full.isVisible = false
        WindowCompat.getInsetsController(window, ui.root).show(WindowInsetsCompat.Type.systemBars())
    }

    override fun onStart() {
        super.onStart()
        ui.web.onResume()
        // Vừa bật Tailscale xong quay lại thì tự nối, không bắt bấm Thử lại.
        if (ui.retry.isVisible) connect()
    }

    override fun onStop() {
        ui.web.onPause() // trang tự ngừng tải hình khi không ai xem
        super.onStop()
    }

    override fun onDestroy() {
        worker.shutdown()
        ui.root.removeAllViews()
        ui.web.destroy()
        super.onDestroy()
    }
}
