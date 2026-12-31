package ai.bizino.camera.host

import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaFormat
import android.os.Bundle
import android.os.Handler
import android.util.Log
import android.util.Size
import android.view.Surface

enum class Quality(val id: String, val width: Int, val height: Int, val fps: Int, val bitrate: Int) {
    LOW("low", 640, 480, 15, 400_000),
    MEDIUM("medium", 1280, 720, 20, 1_200_000),
    HIGH("high", 1920, 1080, 25, 2_500_000);

    companion object {
        fun of(id: String?) = entries.firstOrNull { it.id == id } ?: MEDIUM
    }
}

/** Nén hình từ máy ảnh thành H.264 bằng phần cứng của máy. Mỗi lần đổi cỡ hình thì tạo cái mới. */
class Encoder(size: Size, q: Quality, handler: Handler, private val onFrame: (ByteArray, Long) -> Unit, private val onFail: (Exception) -> Unit) {
    val surface: Surface
    private val codec = MediaCodec.createEncoderByType(MediaFormat.MIMETYPE_VIDEO_AVC)
    @Volatile private var released = false

    private val callback = object : MediaCodec.Callback() {
        override fun onInputBufferAvailable(c: MediaCodec, i: Int) = Unit
        override fun onOutputFormatChanged(c: MediaCodec, f: MediaFormat) = Unit
        override fun onError(c: MediaCodec, e: MediaCodec.CodecException) {
            if (!released) onFail(e)
        }

        override fun onOutputBufferAvailable(c: MediaCodec, i: Int, info: MediaCodec.BufferInfo) {
            if (released) return
            try {
                val b = c.getOutputBuffer(i)
                if (b != null && info.size > 0) {
                    val out = ByteArray(info.size)
                    b.position(info.offset)
                    b.get(out)
                    onFrame(out, info.presentationTimeUs)
                }
                c.releaseOutputBuffer(i, false)
            } catch (e: IllegalStateException) {
                Log.w("Encoder", "bộ nén vừa đóng", e)
            }
        }
    }

    init {
        fun configure(simplest: Boolean) {
            val f = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, size.width, size.height)
            f.setInteger(MediaFormat.KEY_COLOR_FORMAT, MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface)
            f.setInteger(MediaFormat.KEY_BIT_RATE, q.bitrate)
            f.setInteger(MediaFormat.KEY_FRAME_RATE, q.fps)
            f.setFloat("max-fps-to-encoder", q.fps.toFloat())
            f.setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, 10)
            if (simplest) { // mọi máy xem đều đọc được, và khung ra đúng thứ tự khung vào
                f.setInteger(MediaFormat.KEY_PROFILE, MediaCodecInfo.CodecProfileLevel.AVCProfileBaseline)
                f.setInteger(MediaFormat.KEY_LEVEL, MediaCodecInfo.CodecProfileLevel.AVCLevel41)
            }
            codec.setCallback(callback, handler)
            codec.configure(f, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE)
        }
        try {
            configure(true)
        } catch (e: Exception) { // có máy từ chối khai báo kiểu nén dù nén được cỡ hình đó
            Log.w("Encoder", "để máy tự chọn kiểu nén", e)
            codec.reset()
            configure(false)
        }
        surface = codec.createInputSurface()
        codec.start()
    }

    fun requestKeyframe() {
        if (!released) runCatching { codec.setParameters(Bundle().apply { putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0) }) }
    }

    fun release() {
        if (released) return
        released = true
        runCatching { codec.stop() }
        codec.release()
        surface.release()
    }
}
