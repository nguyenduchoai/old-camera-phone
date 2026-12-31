package ai.bizino.camera.host

import ai.bizino.camera.common.ClipAlbum
import ai.bizino.camera.common.clipName
import ai.bizino.camera.mobile.Gallery
import android.content.Context
import android.util.Log
import androidx.annotation.RequiresApi
import androidx.lifecycle.LiveData
import androidx.lifecycle.MutableLiveData
import java.io.File
import java.time.ZoneId

/** Đoạn của hôm nay đang có trong album; [failed] là lần gần nhất chưa chép được. */
data class Copied(val today: Today, val failed: Boolean = false)

/** Cất đoạn hình trạm vừa cắt vào thư viện ảnh của máy này, để Google Photos hay app sao lưu khác đưa lên mạng. */
@RequiresApi(29)
class HostGallery(context: Context, private val settings: Settings) : Gallery {
    companion object {
        const val ALBUM = "Camera Host"
        private val live = MutableLiveData<Copied>()
        val state: LiveData<Copied> get() = live
    }

    private val album = ClipAlbum(context.applicationContext, ALBUM)

    /** Trạm gọi vào từ luồng của Go, từng đoạn một; ném lỗi thì trạm đưa lại sau. */
    override fun save(file: String, camera: String, at: Long) {
        val clip = File(file)
        album.add(clipName(camera, at, ZoneId.systemDefault()), clip, clip.length(), at)
        // Đoạn đã nằm trong album rồi: dọn hay đếm hỏng thì cũng không được bắt trạm chép lại.
        runCatching { album.trim(albumLimit(album.kept().sumOf { it.bytes }, settings.freeBytes())) }.onFailure { Log.w("HostGallery", "dọn album", it) }
        tell(failed = false)
    }

    override fun wants(at: Long) = wantsCopy(settings.galleryHours, at, ZoneId.systemDefault())

    override fun failed() = tell(failed = true)

    fun tell(failed: Boolean) {
        runCatching { today(album.kept(), System.currentTimeMillis(), ZoneId.systemDefault()) }
            .onSuccess { live.postValue(Copied(it, failed)) }.onFailure { Log.w("HostGallery", "đếm đoạn đã chép", it) }
    }
}
