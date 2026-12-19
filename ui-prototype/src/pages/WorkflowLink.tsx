import { BaseEdge, getBezierPath, useStoreApi, type Connection, type Edge, type EdgeProps } from '@xyflow/react';
import { XYHandle } from '@xyflow/system';
import { useLayoutEffect, useRef, type MouseEvent, type TouchEvent } from 'react';

import { route, type Box } from './workflowLayout';

export type CanvasLink = Edge<{ editable: boolean; boxes: Box[]; lane: number; order?: number; reconnect: (connection: Connection) => void }, 'workflowLink'>;

function WorkflowLink(edge: EdgeProps<CanvasLink>) {
  const store = useStoreApi();
  const lookup = store.getState().nodeLookup;
  const moving = lookup.get(edge.source)?.dragging || lookup.get(edge.target)?.dragging;
  const [path, labelX, labelY] = moving ? getBezierPath(edge) : route(
    { x: edge.sourceX, y: edge.sourceY }, { x: edge.targetX, y: edge.targetY },
    edge.data?.boxes ?? [], edge.data?.lane ?? 0,
  ) ?? getBezierPath(edge);

  // Keep the reconnect grip on the actual curve, even for steep approaches.
  const grip = useRef<SVGGElement>(null);
  useLayoutEffect(() => {
    const group = grip.current;
    const line = group?.parentElement?.querySelector<SVGPathElement>('.react-flow__edge-path');
    if (!group || !line) return;
    const length = line.getTotalLength();
    const point = line.getPointAtLength(Math.max(length / 2, length - 24));
    group.setAttribute('transform', `translate(${point.x} ${point.y})`);
  }, [path, edge.selected, edge.data?.editable]);

  function dragTarget(event: MouseEvent<SVGCircleElement> | TouchEvent<SVGCircleElement>) {
    if (('button' in event && event.button !== 0) || !edge.sourceHandleId) return;
    event.stopPropagation();
    const state = store.getState();
    XYHandle.onPointerDown(event.nativeEvent, {
      handleDomNode: event.currentTarget,
      autoPanOnConnect: state.autoPanOnConnect,
      connectionMode: state.connectionMode,
      connectionRadius: state.connectionRadius,
      domNode: state.domNode,
      nodeLookup: state.nodeLookup,
      lib: state.lib,
      isTarget: false,
      edgeUpdaterType: 'source',
      handleId: edge.sourceHandleId,
      nodeId: edge.source,
      flowId: state.rfId,
      panBy: state.panBy,
      cancelConnection: state.cancelConnection,
      onConnect: edge.data?.reconnect,
      isValidConnection: state.isValidConnection,
      updateConnection: state.updateConnection,
      getTransform: () => store.getState().transform,
      getFromHandle: () => store.getState().connection.fromHandle,
      dragThreshold: state.connectionDragThreshold,
    });
  }

  return <>
    <BaseEdge id={edge.id} markerEnd={edge.markerEnd} path={path} interactionWidth={edge.interactionWidth} style={{ stroke: 'var(--workflow-edge)' }}
      label={edge.data?.order} labelX={labelX} labelY={labelY} />
    {edge.selected && edge.data?.editable && <g ref={grip}>
      <circle r={6} className="workflow-link-grip" aria-hidden="true" />
      <circle r={13} className="workflow-link-hit nopan" aria-label="拖动改接连线"
        onMouseDown={dragTarget} onTouchStart={dragTarget} />
    </g>}
  </>;
}

export const workflowEdgeTypes = { workflowLink: WorkflowLink };
