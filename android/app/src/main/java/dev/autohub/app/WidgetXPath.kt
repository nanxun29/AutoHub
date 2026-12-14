package dev.autohub.app

import javax.xml.parsers.DocumentBuilderFactory
import javax.xml.xpath.XPathConstants
import javax.xml.xpath.XPathFactory
import org.w3c.dom.NodeList

internal fun selectByXPath(widgets: List<AndroidWidget>, expression: String): List<AndroidWidget> {
    if (expression.isEmpty()) return widgets
    require(expression.length <= 1024 && expression.isNotBlank())
    val document = DocumentBuilderFactory.newInstance().newDocumentBuilder().newDocument()
    val root = document.createElement("hierarchy")
    document.appendChild(root)
    val stack = mutableListOf(root)
    val parents = mutableMapOf("" to root)
    widgets.forEachIndexed { index, widget ->
        while (stack.size > widget.depth + 1) stack.removeAt(stack.lastIndex)
        val element = document.createElement("node")
        widget.attributes.forEach { (key, value) -> element.setAttribute(key, value) }
        element.setAttribute("nodeId", index.toString())
        if (widget.path.isEmpty()) {
            stack.last().appendChild(element)
            stack.add(element)
        } else {
            var key = ""
            var parent = root
            val parts = widget.path.split('/')
            for (part in parts.dropLast(1)) {
                key = if (key.isEmpty()) part else "$key/$part"
                parent = parents.getOrPut(key) {
                    // Retain skipped ancestors without copying hidden or password text.
                    document.createElement("group").also { parent.appendChild(it) }
                }
            }
            element.setAttribute("index", parts.last())
            parent.appendChild(element)
            parents[widget.path] = element
        }
    }
    val nodes = XPathFactory.newInstance().newXPath().evaluate(expression, document, XPathConstants.NODESET) as NodeList
    return (0 until nodes.length).map { i ->
        val element = nodes.item(i)
        require(element.nodeName == "node") { "XPath 必须返回控件节点" }
        widgets[element.attributes.getNamedItem("nodeId").nodeValue.toInt()]
    }
}
