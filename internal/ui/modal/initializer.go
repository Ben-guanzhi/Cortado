package modal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"gide/internal/spring"
)

type InitializerCallbacks struct {
	Generate func(context.Context, spring.ProjectRequest, string) (string, error)
	Open     func(string)
	Close    func()
	Update   func(func()) error
}

var featuredDependencies = map[string]bool{
	"web": true, "actuator": true, "data-jpa": true, "security": true,
	"data-redis": true, "test": true,
}

func InitializerWizard(ctx context.Context, metadata spring.InitializerMetadata, target string, callbacks InitializerCallbacks) (tview.Primitive, error) {
	wizard, err := newInitializerWizard(ctx, metadata, target, callbacks)
	if err != nil {
		return nil, err
	}
	return wizard.frame, nil
}

type initializerWizard struct {
	ctx       context.Context
	callbacks InitializerCallbacks
	step      int
	frame     *tview.Flex
	header    *tview.TextView
	content   *tview.Flex
	form      *tview.Form
	status    *tview.TextView

	group        *tview.InputField
	artifact     *tview.InputField
	name         *tview.InputField
	packageName  *tview.InputField
	java         *tview.DropDown
	build        *tview.DropDown
	packaging    *tview.DropDown
	boot         *tview.DropDown
	search       *tview.InputField
	dependencies *tview.Table
	target       *tview.InputField
	preview      *tview.TextView

	metadata       spring.InitializerMetadata
	catalog        []spring.MetadataOption
	selected       map[string]bool
	packageEdited  bool
	settingPackage bool
	generating     bool
	cancelGenerate context.CancelFunc
	finishOnce     sync.Once
}

func newInitializerWizard(ctx context.Context, metadata spring.InitializerMetadata, target string, callbacks InitializerCallbacks) (*initializerWizard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if callbacks.Generate == nil || callbacks.Open == nil || callbacks.Close == nil {
		return nil, errors.New("Initializr wizard callbacks are incomplete")
	}
	w := &initializerWizard{
		ctx: ctx, callbacks: callbacks, metadata: metadata,
		selected: make(map[string]bool), catalog: metadata.Dependencies(),
		frame:   tview.NewFlex().SetDirection(tview.FlexRow),
		header:  tview.NewTextView().SetDynamicColors(true).SetWrap(true),
		content: tview.NewFlex().SetDirection(tview.FlexRow),
		form:    tview.NewForm(), status: tview.NewTextView().SetDynamicColors(true).SetWrap(true),
		group:       tview.NewInputField().SetLabel("Group: ").SetFieldWidth(38),
		artifact:    tview.NewInputField().SetLabel("Artifact: ").SetFieldWidth(30),
		name:        tview.NewInputField().SetLabel("Name: ").SetFieldWidth(38),
		packageName: tview.NewInputField().SetLabel("Package: ").SetFieldWidth(42),
		java:        tview.NewDropDown(), build: tview.NewDropDown(), packaging: tview.NewDropDown(), boot: tview.NewDropDown(),
		search:       tview.NewInputField().SetLabel("Search all dependencies: ").SetFieldWidth(36),
		dependencies: tview.NewTable().SetSelectable(true, false).SetFixed(0, 0),
		target:       tview.NewInputField().SetLabel("Parent directory: ").SetFieldWidth(55),
		preview:      tview.NewTextView().SetDynamicColors(true).SetWrap(true),
	}
	w.group.SetText("com.example")
	w.artifact.SetChangedFunc(func(value string) {
		if !w.packageEdited {
			w.setDefaultPackage()
		}
		w.name.SetText(strings.TrimSpace(value))
	})
	w.group.SetChangedFunc(func(value string) {
		if !w.packageEdited {
			w.setDefaultPackage()
		}
	})
	w.packageName.SetChangedFunc(func(string) {
		if !w.settingPackage {
			w.packageEdited = true
		}
	})
	w.java.SetLabel("Java: ")
	w.build.SetLabel("Build: ")
	w.packaging.SetLabel("Packaging: ")
	w.boot.SetLabel("Spring Boot: ")
	w.java.SetOptions(optionLabels(metadata.JavaVersion.Values), nil)
	w.java.SetCurrentOption(selectionIndex(metadata.JavaVersion.Values, metadata.JavaVersion.Default))
	w.build.SetOptions([]string{"Maven", "Gradle"}, nil)
	w.packaging.SetOptions(optionLabels(metadata.Packaging.Values), nil)
	w.packaging.SetCurrentOption(selectionIndex(metadata.Packaging.Values, metadata.Packaging.Default))
	w.boot.SetOptions(optionLabels(metadata.BootVersion.Values), nil)
	w.boot.SetCurrentOption(selectionIndex(metadata.BootVersion.Values, metadata.BootVersion.Default))
	w.artifact.SetText("demo")
	w.target.SetText(target)
	w.search.SetChangedFunc(func(string) { w.renderDependencies() })
	w.dependencies.SetSelectedFunc(func(row, _ int) {
		if row > 0 {
			w.toggleDependency(row - 1)
		}
	})
	w.form.AddButton("Back", w.back).AddButton("Next", w.next).AddButton("Generate", w.generate).AddButton("Cancel", w.close)
	w.form.SetBorder(true).SetTitle("Wizard")
	w.frame.SetBorder(true)
	w.frame.AddItem(w.header, 2, 0, false).
		AddItem(w.content, 0, 1, true).
		AddItem(w.status, 2, 0, false).
		AddItem(w.form, 3, 0, true)
	w.frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil {
			w.close()
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			w.close()
			return nil
		}
		if !w.generating && event.Key() == tcell.KeyRight && event.Modifiers()&tcell.ModAlt != 0 {
			w.next()
			return nil
		}
		if !w.generating && event.Key() == tcell.KeyLeft && event.Modifiers()&tcell.ModAlt != 0 {
			w.back()
			return nil
		}
		return event
	})
	w.showStep(0)
	return w, nil
}

func (w *initializerWizard) showStep(step int) {
	w.step = step
	w.status.SetText("")
	w.content.Clear()
	w.form.GetButton(0).SetDisabled(step == 0 || w.generating)
	w.form.GetButton(1).SetDisabled(step == 3 || w.generating)
	w.form.GetButton(2).SetDisabled(step != 3 || w.generating)
	w.form.GetButton(3).SetDisabled(false)
	w.frame.SetTitle(fmt.Sprintf("New Spring Boot project — Step %d/4", step+1))
	switch step {
	case 0:
		w.header.SetText("Enter the Maven coordinates and project defaults.")
		fields := tview.NewForm().SetButtonsAlign(tview.AlignLeft).
			AddFormItem(w.group).AddFormItem(w.artifact)
		other := tview.NewForm().SetButtonsAlign(tview.AlignLeft).
			AddFormItem(w.name).AddFormItem(w.packageName).
			AddFormItem(w.java).AddFormItem(w.build).AddFormItem(w.packaging)
		w.content.AddItem(fields, 0, 1, true).AddItem(other, 0, 1, true)
	case 1:
		w.header.SetText("Choose a Spring Boot version. Stable releases are recommended for new projects.")
		versions := tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(w.boot, 0, 1, true).
			AddItem(w.preview, 0, 1, false)
		w.content.AddItem(versions, 0, 1, true)
		w.preview.SetText("[yellow]Snapshot versions may change without notice.[-]")
	case 2:
		w.header.SetText("Select dependencies. Search includes the complete Spring Initializr catalog.")
		w.content.AddItem(w.search, 2, 0, true).AddItem(w.dependencies, 0, 1, true)
		w.renderDependencies()
	case 3:
		w.header.SetText("Choose a parent directory. The project will be created in <parent>/<artifact>.")
		pathForm := tview.NewForm().SetButtonsAlign(tview.AlignLeft).AddFormItem(w.target)
		w.content.AddItem(pathForm, 0, 1, true).AddItem(w.preview, 0, 1, false)
		w.updatePreview()
	}
}

func (w *initializerWizard) next() {
	if w.generating || w.step >= 3 {
		return
	}
	if w.step == 0 {
		request := w.request()
		if err := request.Validate(); err != nil {
			w.status.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
			return
		}
	}
	w.showStep(w.step + 1)
}

func (w *initializerWizard) back() {
	if !w.generating && w.step > 0 {
		w.showStep(w.step - 1)
	}
}

func (w *initializerWizard) generate() {
	if w.generating || w.step != 3 {
		return
	}
	request := w.request()
	if err := request.Validate(); err != nil {
		w.status.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
		return
	}
	target := strings.TrimSpace(w.target.GetText())
	if target == "" {
		w.status.SetText("[red]Target parent directory is required.[-]")
		return
	}
	if absolute, err := filepath.Abs(target); err == nil {
		target = absolute
	}
	destination := filepath.Join(target, request.Artifact)
	if entries, err := os.ReadDir(destination); err == nil && len(entries) > 0 {
		w.status.SetText("[red]Target directory is not empty: " + tview.Escape(destination) + "[-]")
		return
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.status.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
		return
	}
	w.generating = true
	generateCtx, cancel := context.WithCancel(w.ctx)
	w.cancelGenerate = cancel
	w.status.SetText("[yellow]Generating and downloading project...[-]")
	w.form.GetButton(3).SetLabel("Cancel generation")
	w.form.GetButton(0).SetDisabled(true)
	w.form.GetButton(1).SetDisabled(true)
	w.form.GetButton(2).SetDisabled(true)
	go func() {
		defer cancel()
		projectPath, err := w.callbacks.Generate(generateCtx, request, target)
		update := func() {
			w.generating = false
			w.cancelGenerate = nil
			w.form.GetButton(3).SetLabel("Cancel")
			if err != nil {
				if generateCtx.Err() != nil {
					w.status.SetText("[yellow]Generation canceled.[-]")
				} else {
					w.status.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
				}
				w.form.GetButton(0).SetDisabled(false)
				w.form.GetButton(1).SetDisabled(false)
				w.form.GetButton(2).SetDisabled(false)
				return
			}
			w.finishOnce.Do(func() {
				w.callbacks.Close()
				w.callbacks.Open(projectPath)
			})
		}
		if w.callbacks.Update != nil {
			_ = w.callbacks.Update(update)
		} else {
			update()
		}
	}()
}

func (w *initializerWizard) close() {
	w.finishOnce.Do(func() {
		if w.cancelGenerate != nil {
			w.cancelGenerate()
		}
		w.callbacks.Close()
	})
}

func (w *initializerWizard) setDefaultPackage() {
	w.settingPackage = true
	w.packageName.SetText(strings.TrimSpace(w.group.GetText()) + "." + sanitizePackageSegment(w.artifact.GetText()))
	w.settingPackage = false
}

func (w *initializerWizard) request() spring.ProjectRequest {
	java, _ := w.java.GetCurrentOption()
	buildIndex, _ := w.build.GetCurrentOption()
	packaging, _ := w.packaging.GetCurrentOption()
	boot, _ := w.boot.GetCurrentOption()
	if java < 0 {
		java = selectionIndex(w.metadata.JavaVersion.Values, w.metadata.JavaVersion.Default)
	}
	if buildIndex < 0 {
		buildIndex = 0
	}
	if packaging < 0 {
		packaging = selectionIndex(w.metadata.Packaging.Values, w.metadata.Packaging.Default)
	}
	if boot < 0 {
		boot = selectionIndex(w.metadata.BootVersion.Values, w.metadata.BootVersion.Default)
	}
	dependencies := make([]string, 0, len(w.selected))
	for id := range w.selected {
		dependencies = append(dependencies, id)
	}
	sort.Strings(dependencies)
	return spring.ProjectRequest{
		Group: strings.TrimSpace(w.group.GetText()), Artifact: strings.TrimSpace(w.artifact.GetText()),
		Name: strings.TrimSpace(w.name.GetText()), PackageName: strings.TrimSpace(w.packageName.GetText()),
		JavaVersion: w.metadata.JavaVersion.Values[java].ID, BuildTool: []string{"maven", "gradle"}[buildIndex],
		Packaging: w.metadata.Packaging.Values[packaging].ID, BootVersion: w.metadata.BootVersion.Values[boot].ID,
		Dependencies: dependencies,
	}
}

func (w *initializerWizard) renderDependencies() {
	w.dependencies.Clear()
	w.dependencies.SetCell(0, 0, tview.NewTableCell("Select a dependency").SetSelectable(false).SetExpansion(1))
	query := strings.ToLower(strings.TrimSpace(w.search.GetText()))
	row := 1
	for _, dependency := range w.catalog {
		if query == "" && !featuredDependencies[dependency.ID] {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(dependency.ID+" "+dependency.Name+" "+dependency.Description), query) {
			continue
		}
		mark := " "
		if w.selected[dependency.ID] {
			mark = "x"
		}
		label := fmt.Sprintf("[%s] %s", mark, dependency.Name)
		if dependency.Description != "" {
			label += " — " + dependency.Description
		}
		w.dependencies.SetCell(row, 0, tview.NewTableCell(tview.Escape(label)).SetExpansion(1))
		row++
	}
	if w.dependencies.GetRowCount() > 1 {
		w.dependencies.Select(1, 0)
	}
}

func (w *initializerWizard) toggleDependency(row int) {
	visible := w.visibleDependencies()
	if row < 0 || row >= len(visible) {
		return
	}
	id := visible[row].ID
	if w.selected[id] {
		delete(w.selected, id)
	} else {
		w.selected[id] = true
	}
	w.renderDependencies()
}

func (w *initializerWizard) visibleDependencies() []spring.MetadataOption {
	query := strings.ToLower(strings.TrimSpace(w.search.GetText()))
	var result []spring.MetadataOption
	for _, dependency := range w.catalog {
		if query == "" && !featuredDependencies[dependency.ID] {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(dependency.ID+" "+dependency.Name+" "+dependency.Description), query) {
			continue
		}
		result = append(result, dependency)
	}
	return result
}

func (w *initializerWizard) updatePreview() {
	request := w.request()
	destination := filepath.Join(strings.TrimSpace(w.target.GetText()), request.Artifact)
	text := fmt.Sprintf("Project: %s\nGroup: %s\nArtifact: %s\nPackage: %s\nJava: %s\nSpring Boot: %s\nBuild: %s\nPackaging: %s\nDependencies: %s\n\nDestination: %s",
		request.Name, request.Group, request.Artifact, request.PackageName, request.JavaVersion,
		request.BootVersion, request.BuildTool, request.Packaging, strings.Join(request.Dependencies, ", "), destination)
	w.preview.SetText(tview.Escape(text))
}

func InitializerLoading(ctx context.Context, message string, loadErr error, retry, close func()) (tview.Primitive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetText(tview.Escape(message))
	form := tview.NewForm()
	if loadErr != nil {
		text.SetText("[red]" + tview.Escape(loadErr.Error()) + "[-]\n\nCheck your network connection and try again.")
		form.AddButton("Retry", retry)
	}
	form.AddButton("Cancel", close).SetBorder(true).SetTitle("Spring Initializr")
	frame := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(text, 0, 1, false).AddItem(form, 3, 0, true)
	frame.SetBorder(true).SetTitle("New Spring Boot project")
	frame.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ctx.Err() != nil || event.Key() == tcell.KeyEscape {
			close()
			return nil
		}
		return event
	})
	return frame, nil
}

func optionLabels(options []spring.MetadataOption) []string {
	labels := make([]string, len(options))
	for index, option := range options {
		labels[index] = option.Name
	}
	return labels
}

func selectionIndex(options []spring.MetadataOption, id string) int {
	for index, option := range options {
		if option.ID == id {
			return index
		}
	}
	return 0
}

func sanitizePackageSegment(value string) string {
	var result strings.Builder
	for _, character := range strings.TrimSpace(value) {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '_' {
			result.WriteRune(character)
		} else {
			result.WriteByte('_')
		}
	}
	if result.Len() == 0 {
		return "app"
	}
	return result.String()
}
