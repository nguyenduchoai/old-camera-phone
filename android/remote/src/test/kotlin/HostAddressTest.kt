package ai.bizino.camera.remote

import org.junit.Assert.assertEquals
import org.junit.Test

class HostAddressTest {
    @Test fun nhanDiaChiTrongTailscale() {
        for ((vao, ra) in mapOf(
            "http://100.64.0.2" to "http://100.64.0.2",
            " 100.101.102.103 \n" to "http://100.101.102.103",
            "HTTP://100.127.255.254/xem-lai?camera=host" to "http://100.127.255.254",
            "https://camera.abc-def.ts.net/" to "https://camera.abc-def.ts.net",
            "camera.abc-def.ts.net" to "http://camera.abc-def.ts.net",
        )) assertEquals(vao, ra, hostAddress(vao))
    }

    @Test fun tuChoiMoiThuKhac() {
        for (vao in listOf(
            "", "xin chao", "https://example.com", "http://192.168.1.5", "http://100.63.0.1", "http://100.128.0.1", "http://100.64.0",
            "http://100.64.0.2.trang-la.example", "https://ts.net", "https://trang-la-ts.net", "http://ai@100.64.0.2", "http://100.64.0.2:8080",
            "http://trang-la.example/100.64.0.2", "https://100.64.0.2", "javascript:alert(1)", "WIFI:S:nha;T:WPA;P:x;;", "file:///100.64.0.2",
        )) assertEquals(vao, null, hostAddress(vao))
    }

    @Test fun docMaMoi() {
        val link = "http://100.64.0.2/moi#K7Q2MZXW4T6R3P5N7L2J4H6G3F"
        assertEquals("http://100.64.0.2", hostAddress(link))
        assertEquals("K7Q2MZXW4T6R3P5N7L2J4H6G3F", inviteCode(" $link\n"))
        for (vao in listOf("http://100.64.0.2", "http://100.64.0.2/moi", "http://100.64.0.2/moi#", "http://100.64.0.2/xem-lai#abc", "100.64.0.2", "xin chao"))
            assertEquals(vao, null, inviteCode(vao))
    }
}
