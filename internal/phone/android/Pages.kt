package dev.mygo

import android.app.Activity
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Color
import android.net.Uri
import android.os.Message
import android.view.View
import android.view.ViewGroup
import android.view.ViewTreeObserver
import android.webkit.ConsoleMessage
import android.webkit.GeolocationPermissions
import android.webkit.MimeTypeMap
import android.webkit.PermissionRequest
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebView
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat

/**
 * What the pages ask of the system that MyGo's web view does not answer, or not whole: files
 * picked (several at once come in the answer's clip, which MyGo drops; of the types a page takes
 * only the first was offered), a video or anything else shown full screen, and no picture of its
 * own in a video's place till it has one.
 */
object Pages {
    fun open() {
        val root = HostImpl.root
        // Each page's web view as it is put in, laid out before it can be touched.
        val laid = ViewTreeObserver.OnGlobalLayoutListener { take(root) }
        root.addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
            override fun onViewAttachedToWindow(v: View) = v.viewTreeObserver.addOnGlobalLayoutListener(laid)
            override fun onViewDetachedFromWindow(v: View) = v.viewTreeObserver.removeOnGlobalLayoutListener(laid)
        })
        if (root.isAttachedToWindow) root.viewTreeObserver.addOnGlobalLayoutListener(laid)
    }

    private fun take(v: View) {
        if (v is WebView) {
            val was = v.webChromeClient
            if (was != null && was !is PageClient) v.webChromeClient = PageClient(was)
        } else if (v is ViewGroup) {
            for (i in 0 until v.childCount) take(v.getChildAt(i))
        }
    }

    /** What js, run in the page in front, comes to; "null" with none, or one that does not answer. */
    fun ask(js: String, answer: (String) -> Unit) {
        val web = front(HostImpl.root) ?: return answer("null")
        var told = false
        val tell = { s: String -> if (!told) { told = true; answer(s) } }
        web.evaluateJavascript(js) { tell(it ?: "null") }
        web.postDelayed({ tell("null") }, 1000)
    }

    private fun front(v: View): WebView? = when {
        !v.isShown || v.width == 0 -> null
        v is WebView -> v
        v is ViewGroup -> (v.childCount - 1 downTo 0).firstNotNullOfOrNull { front(v.getChildAt(it)) }
        else -> null
    }

    /** What picks what a page's file field takes. */
    fun picker(p: WebChromeClient.FileChooserParams): Intent {
        val types = p.acceptTypes.orEmpty().flatMap { it.split(',', ';') }.map { it.trim().lowercase() }.filter { it.isNotEmpty() }
            .map { if (it.startsWith(".")) MimeTypeMap.getSingleton().getMimeTypeFromExtension(it.drop(1)) ?: "*/*" else it }
            .distinct()
        val one = types.singleOrNull() ?: "*/*"
        val i = Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE).setType(one)
        if (types.size > 1 && "*/*" !in types) i.putExtra(Intent.EXTRA_MIME_TYPES, types.toTypedArray())
        return i.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, p.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE)
    }

    /** What was picked: in the clip, several or one by some phones' pickers, else the data. */
    fun picked(result: Int, data: Intent?): Array<Uri>? {
        if (result != Activity.RESULT_OK || data == null) return null
        val clip = data.clipData
        val all = if (clip == null) emptyList() else List(clip.itemCount) { clip.getItemAt(it).uri }.filterNotNull()
        return (all.ifEmpty { listOfNotNull(data.data) }).ifEmpty { null }?.toTypedArray()
    }
}

/** MyGo's answers to a page, [was], but for those of Pages. */
private class PageClient(private val was: WebChromeClient) : WebChromeClient() {
    override fun onReceivedTitle(view: WebView, title: String?) = was.onReceivedTitle(view, title)
    override fun onConsoleMessage(m: ConsoleMessage) = was.onConsoleMessage(m)
    override fun onCreateWindow(view: WebView, dialog: Boolean, gesture: Boolean, msg: Message) = was.onCreateWindow(view, dialog, gesture, msg)
    override fun onCloseWindow(window: WebView) = was.onCloseWindow(window)
    override fun onPermissionRequest(request: PermissionRequest) {
        if (PermissionRequest.RESOURCE_AUDIO_CAPTURE in request.resources) Voice.asked()
        was.onPermissionRequest(request)
    }

    override fun onGeolocationPermissionsShowPrompt(origin: String, callback: GeolocationPermissions.Callback) =
        was.onGeolocationPermissionsShowPrompt(origin, callback)

    override fun onShowFileChooser(view: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
        try {
            PluginHost.startForResult(Pages.picker(params)) { result, data -> callback.onReceiveValue(Pages.picked(result, data)) }
        } catch (e: Exception) { // no app picks such files: none picked, and the field can be pressed again
            android.util.Log.w("iridium", "no file picker", e)
            callback.onReceiveValue(null)
        }
        return true
    }

    private val blank = Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
    override fun getDefaultVideoPoster(): Bitmap = blank

    private var full: View? = null
    private var gone: CustomViewCallback? = null
    private val back = object : OnBackPressedCallback(true) {
        override fun handleOnBackPressed() = leave()
    }

    override fun onShowCustomView(view: View, callback: CustomViewCallback) {
        val a = PluginHost.activity as? ComponentActivity
        if (a == null || full != null) return callback.onCustomViewHidden()
        full = view
        gone = callback
        view.setBackgroundColor(Color.BLACK)
        (a.window.decorView as ViewGroup).addView(view, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        HostImpl.root.visibility = View.INVISIBLE // the rail draws on a surface of its own, over this
        bars(a)?.run {
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            hide(WindowInsetsCompat.Type.systemBars())
        }
        a.onBackPressedDispatcher.addCallback(back)
    }

    override fun onHideCustomView() = leave()

    private fun leave() {
        val v = full ?: return
        full = null
        back.remove()
        (v.parent as? ViewGroup)?.removeView(v)
        HostImpl.root.visibility = View.VISIBLE
        PluginHost.activity?.let { bars(it)?.show(WindowInsetsCompat.Type.systemBars()) }
        gone?.onCustomViewHidden()
        gone = null
    }

    private fun bars(a: Activity): WindowInsetsControllerCompat? = WindowCompat.getInsetsController(a.window, a.window.decorView)
}
