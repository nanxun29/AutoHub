package dev.autohub.app

import android.graphics.Rect
import android.os.SystemClock
import android.view.accessibility.AccessibilityEvent
import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.abs

/** Records only semantic clicks and approximate scrolls in the explicitly selected app. */
internal class LocalSteps {
    private var session: WidgetTreeSession? = null
    private var nodes = JSONArray()
    private var until = 0L
    private var lastScroll = -1000L

    @Synchronized fun start(target: String) {
        require(target.matches(Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+"))) { "请输入目标应用包名" }
        check(session == null) { "已有录制，请先结束" }
        val tree = WidgetTreeSession()
        try {
            tree.query(6) { it.watch(target) { event ->
                if (event.packageName?.toString() == target && !event.isPassword) {
                    runCatching { capture(tree, event) }
                }
            } }
            session = tree
            nodes = JSONArray()
            until = SystemClock.elapsedRealtime() + 300000
            lastScroll = -1000L
            android.os.Handler(android.os.Looper.getMainLooper()).postDelayed({ expire(tree) },300000)
        } catch (error: Exception) {
            tree.close()
            throw error
        }
    }

    @Synchronized private fun expire(tree: WidgetTreeSession) {
        if (session === tree) {
            session = null
            tree.close()
        }
    }

    @Synchronized private fun capture(tree: WidgetTreeSession, event: AccessibilityEvent) {
        if (session !== tree || SystemClock.elapsedRealtime() >= until || nodes.length() >= 100) return
        val scroll = event.eventType == AccessibilityEvent.TYPE_VIEW_SCROLLED
        if (!scroll && event.eventType != AccessibilityEvent.TYPE_VIEW_CLICKED) return
        if (scroll && event.eventTime - lastScroll < 650) return
        val source = event.source ?: return
        val rect = Rect()
        try {
            if (source.isPassword || source.isEditable || !source.isVisibleToUser) return
            source.getBoundsInScreen(rect)
        } finally { source.recycle() }
        val screen = currentDisplay()
        if (!rect.intersect(0,0,screen.width,screen.height)) return
        fun point(x: Double,y: Double) = JSONObject().put("mode","screen")
            .put("orientation", if(screen.width>screen.height) "landscape" else "portrait")
            .put("values",JSONArray().put((rect.left+rect.width()*x)/screen.width).put((rect.top+rect.height()*y)/screen.height))
        val index = nodes.length()
        val n = JSONObject().put("id","local_$index").put("recognition","DirectHit")
            .put("x",(index%4)*320).put("y",(index/4)*260)
        val coords = JSONObject()
        if (scroll) {
            val dx=event.scrollDeltaX
            val dy=event.scrollDeltaY
            if (dx==0 && dy==0) return
            val horizontal=abs(dx)>abs(dy)
            val start=if ((if(horizontal)dx else dy)>0) 0.78 else 0.22
            fun at(t:Double)=if(horizontal)point(t,0.5) else point(0.5,t)
            coords.put("begin",at(start)).put("end",at(1-start))
            n.put("label","滚动（估算）").put("action","Swipe").put("duration",450)
            lastScroll=event.eventTime
        } else {
            coords.put("target",point(0.5,0.5))
            n.put("label","控件点击").put("action","Click")
        }
        if(index>0)nodes.getJSONObject(index-1).put("next","local_$index")
        nodes.put(n.put("coordinates",coords))
        if(nodes.length()>=100)expire(tree)
    }

    @Synchronized fun stop(): String {
        session?.let { expire(it) }
        val result=JSONObject().put("format","autohub.nodes.v1").put("nodes",nodes).toString()
        nodes=JSONArray()
        return result
    }
}
