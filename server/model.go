package main

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

type JSON json.RawMessage

func (j JSON) Value() (driver.Value, error) {
	if len(j) == 0 {
		return nil, nil
	}
	return string(j), nil
}
func (j JSON) MarshalJSON() ([]byte, error)      { return json.RawMessage(j).MarshalJSON() }
func (j *JSON) UnmarshalJSON(value []byte) error { return (*json.RawMessage)(j).UnmarshalJSON(value) }
func (j *JSON) Scan(value any) error {
	switch data := value.(type) {
	case []byte:
		*j = append((*j)[:0], data...)
	case string:
		*j = append((*j)[:0], data...)
	case nil:
		*j = nil
	default:
		return fmt.Errorf("unexpected JSON value %T", value)
	}
	return nil
}
func encoded(value any) JSON {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

type WorkflowDefaults struct {
	Timeout    *int `json:"timeout,omitempty"`
	Attempts   *int `json:"attempts,omitempty"`
	IntervalMs *int `json:"intervalMs,omitempty"`
}

type Action struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Entry        string `json:"entry"`
	Group        string `json:"group,omitempty"`
	DefaultCheck *bool  `json:"defaultCheck,omitempty"`
}

type DisplayConfig struct {
	IgnoreAppOrientation bool   `json:"ignoreAppOrientation,omitempty"`
	PreserveNative       bool   `json:"preserveNative,omitempty"`
	Density              int    `json:"density,omitempty"`
	Mode                 string `json:"mode,omitempty"`        // "", "none", "force_16_9", "widescreen_roi"
	Width                int    `json:"width,omitempty"`       // short side e.g. 720
	Height               int    `json:"height,omitempty"`      // long side e.g. 1280
	Orientation          string `json:"orientation,omitempty"` // "landscape" | "portrait"
}

type AgentConfig struct {
	Entry string `json:"entry,omitempty"` // e.g. "agent/main.py"
}

type Manifest struct {
	BudgetSeconds int            `json:"budgetSeconds,omitempty"`
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Version       string         `json:"version"`
	Description   string         `json:"description"`
	Tasks         []Action       `json:"tasks"`
	Display       *DisplayConfig `json:"display,omitempty"`
	Agent         *AgentConfig   `json:"agent,omitempty"`
}

type Device struct {
	Capabilities   *JSON      `json:"capabilities,omitempty"`
	Health         *JSON      `json:"health,omitempty"`
	ID             string     `gorm:"primaryKey" json:"id"`
	Name           string     `json:"name"`
	TokenHash      string     `json:"-"`
	LastSeen       time.Time  `json:"lastSeen"`
	Revoked        bool       `json:"revoked"`
	Installed      JSON       `json:"installed"`
	ClientVersion     string     `json:"clientVersion,omitempty"`
	ConnectedAt       *time.Time `json:"connectedAt,omitempty"`
	OfflineAlerted    bool       `json:"-"`
	AutoUpdatePlugins bool       `gorm:"column:auto_update_plugins;default:true" json:"autoUpdatePlugins"`
}

type PairingCode struct {
	Hash           string `gorm:"primaryKey"`
	ExpiresAt      time.Time
	TargetDeviceID string
}

type Plugin struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	Draft     JSON      `json:"draft"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Version struct {
	Shared    bool      `json:"shared"`
	PluginID  string    `gorm:"primaryKey" json:"pluginId"`
	Version   string    `gorm:"primaryKey" json:"version"`
	Manifest  JSON      `json:"manifest"`
	Archive   []byte    `json:"-"`
	Signature string    `json:"signature"`
	CreatedAt time.Time `json:"createdAt"`
}

type Configuration struct {
	Rows  []map[string]string `json:"rows,omitempty"`
	Count int                 `json:"count"`
	Vars  map[string]string   `json:"vars,omitempty"`
}

type Task struct {
	ID            string `gorm:"primaryKey" json:"id"`
	DeviceID      string `json:"deviceId"`
	PluginID      string `json:"pluginId"`
	ActionID      string `json:"actionId"`
	Name          string `json:"name"`
	Configuration JSON   `json:"configuration"`
	Position      int64  `gorm:"default:(-)" json:"position"`
	Enabled       *bool  `gorm:"default:true" json:"enabled"`
}

type Item struct {
	TaskID        string        `json:"taskId,omitempty"`
	Name          string        `json:"name"`
	PluginID      string        `json:"pluginId"`
	Version       string        `json:"version"`
	ActionID      string        `json:"actionId"`
	Entry         string        `json:"entry"`
	Configuration Configuration `json:"configuration"`
}

type Run struct {
	Priority         int       `json:"priority,omitempty"`
	ID               string    `gorm:"primaryKey" json:"id"`
	DeviceID         string    `json:"deviceId"`
	Source           string    `json:"source"`
	Items            JSON      `json:"items"`
	Status           string    `json:"status"`
	CurrentItem      int       `json:"currentItem"`
	Progress         int       `json:"progress"`
	HasFailureImage  bool      `json:"hasFailureImage,omitempty"`
	NotifyReceiverID string    `json:"notifyReceiverId,omitempty"`
	NotifyOn         string    `json:"notifyOn,omitempty"`
	ScheduleID         string    `json:"scheduleId,omitempty"`
	OrchestrationRunID string    `gorm:"column:orchestration_run_id" json:"orchestrationRunId,omitempty"`
	Outputs            JSON      `gorm:"column:outputs;type:jsonb" json:"outputs,omitempty"`
	RetryAttempt       int       `json:"retryAttempt,omitempty"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

type RunEvent struct {
	ServerEvent bool      `json:"serverEvent,omitempty"`
	StreamID    int64     `gorm:"autoIncrement" json:"streamId"`
	DeviceID    string    `json:"-"`
	RunID       string    `gorm:"primaryKey" json:"runId"`
	Sequence    int       `gorm:"primaryKey;autoIncrement:false" json:"sequence"`
	Status      string    `json:"status"`
	CurrentItem int       `json:"currentItem"`
	Progress    int       `json:"progress"`
	Message     string    `json:"message"`
	CreatedAt   time.Time `json:"createdAt"`
}

type Command struct {
	Result         string     `json:"-"`
	ResultMessage  string     `json:"-"`
	SentAt         time.Time  `gorm:"-" json:"sentAt"`
	ID             string     `gorm:"primaryKey" json:"id"`
	DeviceID       string     `json:"-"`
	Kind           string     `json:"kind"`
	Payload        JSON       `json:"payload"`
	CreatedAt      time.Time  `json:"createdAt"`
	AcknowledgedAt *time.Time `json:"-"`
}
