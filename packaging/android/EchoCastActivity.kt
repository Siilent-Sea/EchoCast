package org.echocast.companion

import android.app.Activity
import android.net.Uri
import android.os.Bundle
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.TextView
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.Executors
import org.json.JSONObject

/** Host application provides its compatible executable in nativeLibraryDir. */
class EchoCastActivity : Activity() {
    private val io = Executors.newSingleThreadExecutor()
    private var process: Process? = null
    private var view: WebView? = null
    private var origin = ""

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        setContentView(TextView(this).apply { text = "Starting EchoCast…" })
        val profile = File(filesDir, "echocast").apply { mkdirs() }
        val nativeExecutable = File(applicationInfo.nativeLibraryDir, "libechocast_exec.so")
        val log = File(profile, "companion.log")
        val scratch = File(cacheDir, "echocast").apply { mkdirs() }
        io.execute {
            try {
                val builder = ProcessBuilder(nativeExecutable.absolutePath, "--no-browser",
                    "--no-auto-exit", "--host", "127.0.0.1", "--port", "0", "--data-dir", profile.absolutePath)
                    .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.appendTo(log))
                builder.environment()["TMPDIR"] = scratch.absolutePath
                process = builder.start()
                repeat(80) {
                    val readyOrigin = ready(profile)
                    if (readyOrigin != null) {
                        origin = readyOrigin
                        runOnUiThread { if (!isFinishing && !isDestroyed) openConsole() }
                        return@execute
                    }
                    Thread.sleep(150)
                }
                failed()
            } catch (_: Exception) {
                failed()
            }
        }
    }

    private fun ready(profile: File): String? {
        return try {
            val instance = JSONObject(File(profile, "instance.json").readText())
            val port = instance.getInt("port")
            if (instance.optString("host") != "127.0.0.1" || port !in 1..65535) return null
            val address = "http://127.0.0.1:$port"
            val request = URL("$address/api/v1/health").openConnection() as HttpURLConnection
            request.connectTimeout = 300
            request.readTimeout = 300
            request.instanceFollowRedirects = false
            try {
                if (request.responseCode != 200) return null
                val buffer = ByteArray(8192)
                val count = request.inputStream.use { it.read(buffer) }
                if (count <= 0) return null
                val health = JSONObject(String(buffer, 0, count, Charsets.UTF_8))
                if (health.optString("instance_id") == instance.getString("instance_id") &&
                    health.optString("version").isNotEmpty()) address else null
            } finally {
                request.disconnect()
            }
        } catch (_: Exception) { null }
    }

    private fun openConsole() {
        val web = WebView(this)
        web.settings.javaScriptEnabled = true
        web.settings.domStorageEnabled = true
        web.settings.allowFileAccess = false
        web.settings.allowContentAccess = false
        web.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(v: WebView, request: WebResourceRequest): Boolean {
                val u: Uri = request.url
                return u.scheme != "http" || u.host != "127.0.0.1" || u.port != Uri.parse(origin).port
            }
        }
        view = web
        setContentView(web)
        web.loadUrl(origin)
    }

    private fun failed() = runOnUiThread {
        if (!isFinishing && !isDestroyed) setContentView(TextView(this).apply {
            text = "EchoCast could not open its local console."
        })
    }

    override fun onDestroy() {
        view?.destroy()
        io.shutdownNow()
        // The profile may be reused when the web view is recreated. A host
        // app that needs explicit shutdown can invoke the profile's --stop.
        super.onDestroy()
    }
}
