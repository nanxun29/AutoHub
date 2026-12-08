import { BaseEdge, getBezierPath, useStoreApi, type Connection, type Edge, type EdgeProps } from '@xyflow/react';
import { XYHandle } from '@xyflow/system';
import type { MouseEvent, TouchEvent } from 'react';

export type CanvasLink = Edge<{ editable: boolean; order?: number; reconnect: (connection: Connection) => void }, 'workflowLink'>;

function WorkflowLink(edge: EdgeProps<CanvasLink>) {
  const store = useStoreApi();
  const [path, labelX, labelY] = getBezierPath(edge);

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
    <BaseEdge id={edge.id} path={path} interactionWidth={edge.interactionWidth} style={{ stroke: 'var(--workflow-edge)' }}
      label={edge.data?.order} labelX={labelX} labelY={labelY} />
    {edge.selected && edge.data?.editable && <g>
      <circle cx={edge.targetX - 24} cy={edge.targetY} r={6} className="workflow-link-grip" aria-hidden="true" />
      <circle cx={edge.targetX - 24} cy={edge.targetY} r={13} className="workflow-link-hit nopan" aria-label="拖动改接连线"
        onMouseDown={dragTarget} onTouchStart={dragTarget} />
    </g>}
  </>;
}

export const workflowEdgeTypes = { workflowLink: WorkflowLink };
