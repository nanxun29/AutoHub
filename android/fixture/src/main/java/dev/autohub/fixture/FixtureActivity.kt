package dev.autohub.fixture

import android.app.Activity
import android.graphics.Color
import android.os.Bundle
import android.view.Gravity
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView

class FixtureActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setBackgroundColor(Color.WHITE)
        }
        val state = getSharedPreferences("fixture-result", MODE_PRIVATE)
        listOf(Triple("fixture-a", "巡检", Color.rgb(230, 35, 55)), Triple("fixture-b", "校验", Color.rgb(34, 75, 230))).forEach { (key, name, color) ->
            val label = TextView(this).apply { text = "$name：${state.getInt(key, 0)}"; textSize = 20f; setTextColor(Color.BLACK) }
            val button = Button(this).apply {
                text = name
                setTextColor(Color.WHITE)
                setBackgroundColor(color)
                setOnClickListener {
                    val count = state.getInt(key, 0) + 1
                    state.edit().putInt(key, count).apply()
                    label.text = "$name：$count"
                }
            }
            content.addView(label)
            content.addView(button, LinearLayout.LayoutParams((resources.displayMetrics.density * 200).toInt(), (resources.displayMetrics.density * 86).toInt()).apply { bottomMargin = 18 })
        }
        setContentView(content)
    }
}
