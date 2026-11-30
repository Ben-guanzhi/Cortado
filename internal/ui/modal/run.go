package modal

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/spring"
)

type RunConfigListCallbacks struct {
	Run    func(spring.RunConfig)
	New    func()
	Edit   func(spring.RunConfig)
	Delete func(spring.RunConfig)
	Close  func()
}

func RunConfigList(ctx context.Context, title string, configs []spring.RunConfig, callbacks RunConfigListCallbacks) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	configs = append([]spring.RunConfig(nil), configs...)
	list := tview.NewList()
	selected := func() (spring.RunConfig, bool) {
		index := list.GetCurrentItem()
		if index < 0 || index >= len(configs) {
			return spring.RunConfig{}, false
		}
		return configs[index], true
	}
	refresh := func() {
		list.Clear()
		if len(configs) == 0 {
			list.AddItem("No saved configurations", "", 0, nil)
			return
		}
		for _, config := range configs {
			label := config.Name
			if len(config.Profiles) > 0 {
				label += " [" + strings.Join(config.Profiles, ",") + "]"
			}
			list.AddItem(tview.Escape(label+" — "+config.MainClass), "", 0, nil)
		}
	}
	refresh()
	run := func() {
		if config, ok := selected(); ok {
			callbacks.Run(config)
		}
	}
	edit := func() {
		if config, ok := selected(); ok {
			callbacks.Edit(config)
		}
	}
	remove := func() {
		config, ok := selected()
		if !ok {
			return
		}
		for index, candidate := range configs {
			if candidate.Name == config.Name {
				configs = append(configs[:index], configs[index+1:]...)
				break
			}
		}
		refresh()
		callbacks.Delete(config)
	}
	list.SetSelectedFunc(func(int, string, string, rune) { run() })
	form := tview.NewForm().
		AddButton("Run", run).
		AddButton("New", callbacks.New).
		AddButton("Edit", edit).
		AddButton("Delete", remove).
		AddButton("Close", callbacks.Close)
	form.SetBorder(true).SetTitle("Run configurations")
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(list, 0, 3, true).
		AddItem(form, 0, 1, false)
	frame.SetBorder(true).SetTitle(title)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil || event.Key() == tcell.KeyEscape {
			callbacks.Close()
			return nil
		}
		return event
	})
	return frame, nil
}

func RunConfigEditor(ctx context.Context, title string, initial spring.RunConfig, save func(spring.RunConfig) error, cancel func()) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name := tview.NewInputField().SetLabel("Name: ").SetText(initial.Name).SetFieldWidth(32)
	mainClass := tview.NewInputField().SetLabel("Main class: ").SetText(initial.MainClass).SetFieldWidth(42)
	profiles := tview.NewInputField().SetLabel("Profiles (comma separated): ").SetText(strings.Join(initial.Profiles, ",")).SetFieldWidth(32)
	jvmArguments := tview.NewInputField().SetLabel("JVM arguments: ").SetText(strings.Join(initial.JVMArguments, " ")).SetFieldWidth(48)
	environment := tview.NewTextArea().SetLabel("Environment (KEY=VALUE per line): ").SetText(environmentText(initial.Environment), false)
	environment.SetBorderPadding(0, 0, 0, 0)
	errorText := tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	var cancelOnce sync.Once
	showError := func(err error) { errorText.SetText("[red]" + tview.Escape(err.Error()) + "[-]") }
	cancelEditor := func() { cancelOnce.Do(cancel) }
	submit := func() {
		config := spring.RunConfig{
			Name:         strings.TrimSpace(name.GetText()),
			MainClass:    strings.TrimSpace(mainClass.GetText()),
			Profiles:     splitList(profiles.GetText()),
			JVMArguments: strings.Fields(jvmArguments.GetText()),
			Environment:  make(map[string]string),
		}
		parsed, err := parseEnvironment(environment.GetText())
		if err != nil {
			showError(err)
			return
		}
		config.Environment = parsed
		if err := config.Validate(); err != nil {
			showError(err)
			return
		}
		if err := save(config); err != nil {
			showError(err)
			return
		}
	}
	form := tview.NewForm().AddButton("Save", submit).AddButton("Cancel", cancelEditor)
	form.SetBorder(true).SetTitle("Configuration")
	fields := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(name, 0, 1, true).
		AddItem(mainClass, 0, 1, true)
	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(fields, 2, 0, true).
		AddItem(profiles, 1, 0, true).
		AddItem(jvmArguments, 1, 0, true).
		AddItem(environment, 3, 0, true).
		AddItem(errorText, 1, 0, false)
	frame := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(content, 0, 1, true).
		AddItem(form, 3, 0, false)
	frame.SetBorder(true).SetTitle(title)
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil || event.Key() == tcell.KeyEscape {
			cancelEditor()
			return nil
		}
		return event
	})
	return frame, nil
}

func environmentText(environment map[string]string) string {
	keys := make([]string, 0, len(environment))
	for key := range environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+environment[key])
	}
	return strings.Join(lines, "\n")
}

func parseEnvironment(text string) (map[string]string, error) {
	result := make(map[string]string)
	for index, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("environment line %d must use KEY=VALUE", index+1)
		}
		result[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return result, nil
}

func splitList(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

func MainClassChoice(ctx context.Context, classes []spring.MainClass, callback func(spring.MainClass)) (tview.Primitive, error) {
	if len(classes) == 0 {
		return nil, errors.New("no Spring Boot main class was found")
	}
	if len(classes) == 1 {
		callback(classes[0])
		return tview.NewBox(), nil
	}
	labels := make([]string, len(classes))
	for index, class := range classes {
		labels[index] = class.QualifiedName
	}
	return Choice(ctx, "Select main class", "Multiple @SpringBootApplication classes were found.", labels, func(index int) {
		if index >= 0 && index < len(classes) {
			callback(classes[index])
		}
	})
}
