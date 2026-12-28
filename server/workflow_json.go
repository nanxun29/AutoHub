package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

type workflowJSONDocuments struct {
	Pipeline string `json:"pipeline"`
	Manifest string `json:"manifest"`
}

type workflowJSONError struct {
	Document string `json:"document"`
	Message  string `json:"error"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}

func (e *workflowJSONError) Error() string { return e.Message }

func exportWorkflowJSON(graph Workflow) (workflowJSONDocuments, error) {
	expanded, err := expandSubflows(graph, true)
	if err != nil {
		return workflowJSONDocuments{}, err
	}
	pipeline, err := buildWorkflowPipeline(expanded, nil, nil, true)
	if err != nil {
		return workflowJSONDocuments{}, err
	}
	if graph.Manifest.Tasks == nil {
		graph.Manifest.Tasks = []Action{}
	}
	pipelineJSON, err := json.MarshalIndent(pipeline, "", "  ")
	if err != nil {
		return workflowJSONDocuments{}, err
	}
	manifestJSON, err := json.MarshalIndent(graph.Manifest, "", "  ")
	return workflowJSONDocuments{Pipeline: string(pipelineJSON) + "\n", Manifest: string(manifestJSON) + "\n"}, err
}

func workflowJSONFailure(document, source string, err error) *workflowJSONError {
	result := &workflowJSONError{Document: document, Message: err.Error()}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		prefix := source[:min(len(source), max(0, int(syntax.Offset)-1))]
		if strings.Contains(syntax.Error(), "unexpected end") {
			prefix = source
		}
		result.Line = strings.Count(prefix, "\n") + 1
		result.Column = utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:]) + 1
		result.Message = fmt.Sprintf("JSON 语法错误（%s）", syntax.Error())
	}
	return result
}

func readWorkflowJSONObject(source string) (map[string]json.RawMessage, error) {
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(source), &raw); err != nil {
		return nil, err
	}
	return workflowObject(raw)
}

func readWorkflowManifest(source string, previous Manifest, locked bool) (Manifest, error) {
	var manifest Manifest
	fields, err := readWorkflowJSONObject(source)
	if err != nil {
		return manifest, err
	}
	if err := workflowFields(fields, "id", "name", "version", "description", "budgetSeconds", "tasks"); err != nil {
		return manifest, err
	}
	if err := json.Unmarshal([]byte(source), &manifest); err != nil {
		return manifest, err
	}
	if locked && manifest.ID != previous.ID {
		return manifest, fmt.Errorf("id：保存后的插件标识不能修改")
	}
	var tasks []json.RawMessage
	if err := json.Unmarshal(fields["tasks"], &tasks); err != nil {
		return manifest, fmt.Errorf("tasks：须为任务数组")
	}
	seen := map[string]bool{}
	for i, raw := range tasks {
		fields, err := workflowObject(raw)
		if err == nil {
			err = workflowFields(fields, "id", "name", "entry")
		}
		if err != nil {
			return manifest, fmt.Errorf("tasks[%d]：%w", i, err)
		}
		task := manifest.Tasks[i]
		if task.ID != "" && (!identifier.MatchString(task.ID) || seen[task.ID]) {
			return manifest, fmt.Errorf("tasks[%d].id：任务标识无效或重复", i)
		}
		if len(task.Name) > 240 {
			return manifest, fmt.Errorf("tasks[%d].name：任务名称过长", i)
		}
		seen[task.ID] = true
	}
	return manifest, nil
}

func sameWorkflowJSON(a, b []byte) bool {
	var left, right any
	read := func(data []byte, dst *any) error {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		return decoder.Decode(dst)
	}
	return read(a, &left) == nil && read(b, &right) == nil && reflect.DeepEqual(left, right)
}

func applyWorkflowJSON(previous Workflow, locked bool, docs workflowJSONDocuments) (Workflow, error) {
	failManifest := func(err error) error { return workflowJSONFailure("manifest", docs.Manifest, err) }
	failPipeline := func(err error) error { return workflowJSONFailure("pipeline", docs.Pipeline, err) }
	manifest, err := readWorkflowManifest(docs.Manifest, previous.Manifest, locked)
	if err != nil {
		return Workflow{}, failManifest(err)
	}
	raw, err := readWorkflowJSONObject(docs.Pipeline)
	if err != nil {
		return Workflow{}, failPipeline(err)
	}
	if len(raw) > 1500 {
		return Workflow{}, failPipeline(fmt.Errorf("Pipeline 节点超限"))
	}
	fields, loops, returns, err := collapseWorkflowLoops(raw)
	if err != nil {
		return Workflow{}, failPipeline(err)
	}
	result := Workflow{
		Manifest:     manifest,
		Viewport:     previous.Viewport,
		Defaults:     previous.Defaults,
		TaskDefaults: previous.TaskDefaults,
		Nodes:        make([]WorkflowNode, 0, len(fields)),
	}
	if err := validateWorkflowShape(result, true); err != nil {
		return Workflow{}, failManifest(err)
	}
	if len(fields) > 250 {
		return Workflow{}, failPipeline(fmt.Errorf("最多支持 250 个节点"))
	}
	for i, task := range manifest.Tasks {
		if task.Entry != "" {
			if _, exists := fields[task.Entry]; !exists {
				return Workflow{}, failManifest(fmt.Errorf("tasks[%d].entry：节点 %q 不存在", i, task.Entry))
			}
		}
	}

	existing := make(map[string]WorkflowNode, len(previous.Nodes))
	for _, old := range previous.Nodes {
		if _, exists := fields[old.ID]; exists {
			existing[old.ID] = old
		}
	}
	addNode := func(id string) error {
		raw := fields[id]
		node, err := readPipelineNode(id, raw, true)
		if err != nil {
			return fmt.Errorf("节点「%s」：%w", id, err)
		}
		if old, exists := existing[id]; exists {
			node.X, node.Y, node.Label, node.Note, node.Group = old.X, old.Y, old.Label, old.Note, old.Group
			oldFields, err := buildNodePipeline(old, nil, nil, true)
			if err == nil {
				newFields, _ := workflowObject(raw)
				// Preserve labels and form settings such as literal OCR when only the links change.
				for _, link := range []string{"next", "on_error"} {
					delete(oldFields, link)
					delete(newFields, link)
				}
				oldJSON, _ := json.Marshal(oldFields)
				newJSON, _ := json.Marshal(newFields)
				if sameWorkflowJSON(oldJSON, newJSON) {
					old.Next, old.NextBranches, old.OnError = node.Next, node.NextBranches, node.OnError
					node = old
				}
			}
		}
		node.Loop, node.ReturnTo, node.BreakLoop = nil, returns[id].owner, returns[id].stop
		if loop, exists := loops[id]; exists {
			node.Loop = &loop
		}
		if _, err := buildNodePipeline(node, nil, nil, true); err != nil {
			return err
		}
		result.Nodes = append(result.Nodes, node)
		return nil
	}
	for _, old := range previous.Nodes {
		if _, exists := existing[old.ID]; exists {
			if err := addNode(old.ID); err != nil {
				return Workflow{}, failPipeline(err)
			}
		}
	}
	for _, id := range sortedWorkflowKeys(fields) {
		if _, exists := existing[id]; !exists {
			if err := addNode(id); err != nil {
				return Workflow{}, failPipeline(err)
			}
		}
	}
	if err := validateWorkflowShape(result, true); err != nil {
		return Workflow{}, failPipeline(err)
	}
	if err := validateWorkflowLinks(result, true); err != nil {
		return Workflow{}, failPipeline(err)
	}
	if len(loops) != 0 {
		if err := verifyWorkflowLoopHelpers(result, raw, &previous); err != nil {
			return Workflow{}, failPipeline(err)
		}
	}
	placeWorkflowJSONNodes(&result, len(existing))
	return result, nil
}

func placeWorkflowJSONNodes(graph *Workflow, existing int) {
	if existing == len(graph.Nodes) {
		return
	}
	placed := *graph
	placed.Nodes = append([]WorkflowNode(nil), graph.Nodes...)
	layoutWorkflow(&placed)
	for i := existing; i < len(graph.Nodes); i++ {
		x, y := placed.Nodes[i].X, placed.Nodes[i].Y
		for {
			overlap := false
			for _, node := range graph.Nodes[:i] {
				if math.Abs(x-node.X) < 230 && math.Abs(y-node.Y) < 150 {
					overlap = true
					break
				}
			}
			if !overlap {
				break
			}
			y += 160
		}
		graph.Nodes[i].X, graph.Nodes[i].Y = x, y
	}
}

// Decode shared fragments using the same typed node schema as drafts.
func (s *server) readWorkflowSnippet(c *gin.Context) {
	var doc struct {
		Format string         `json:"format"`
		Nodes  []WorkflowNode `json:"nodes"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(&doc); err != nil || doc.Format != "autohub.nodes.v1" || len(doc.Nodes) == 0 || len(doc.Nodes) > 100 {
		fail(c, http.StatusBadRequest, "请选择含 1 至 100 个节点的 AutoHub 片段")
		return
	}
	seen := map[string]bool{}
	for _, n := range doc.Nodes {
		if n.ID == "" || seen[n.ID] || n.Action == "" || n.Recognition == "" || n.X < -1e6 || n.X > 1e6 || n.Y < -1e6 || n.Y > 1e6 {
			fail(c, http.StatusBadRequest, "节点编号重复、缺少必要字段或坐标超限")
			return
		}
		seen[n.ID] = true
	}
	c.JSON(http.StatusOK, doc)
}

func (s *server) exportWorkflowJSON(c *gin.Context) {
	var graph Workflow
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)
	if err := c.ShouldBindJSON(&graph); err != nil || len(graph.Nodes) > maxExpandedNodes {
		fail(c, http.StatusBadRequest, "草稿格式无效或超限")
		return
	}
	documents, err := exportWorkflowJSON(graph)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusOK, documents)
}

func (s *server) applyWorkflowJSON(c *gin.Context) {
	var input struct {
		Graph  Workflow `json:"graph"`
		Locked bool     `json:"locked"`
		workflowJSONDocuments
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Graph.Nodes) > 250 {
		fail(c, http.StatusBadRequest, "JSON 编辑请求无效或超限")
		return
	}
	graph, err := applyWorkflowJSON(input.Graph, input.Locked, input.workflowJSONDocuments)
	if err != nil {
		c.JSON(http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, graph)
}
