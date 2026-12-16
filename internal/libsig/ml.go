// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("ml", `
# X is a list of rows of int/float features, y a list of int/float
linearRegression(list of list of any, list of any) ml.Model -- Fits an ordinary least squares regression of the targets on the feature rows.
ridge(list of list of any, list of any, int|float) ml.Model -- Fits an L2-regularized least squares regression; alpha >= 0 shrinks the coefficients, not the intercept.
lasso(list of list of any, list of any, int|float) ml.Model -- Fits an L1-regularized regression by coordinate descent, driving small coefficients to exactly 0.
kNN(list of list of any, list of any, int) ml.Model -- Fits a k-nearest-neighbours classifier that predicts by Euclidean majority vote of the k nearest labels.
kNNRegressor(list of list of any, list of any, int) ml.Model -- Fits a k-nearest-neighbours regressor that predicts the mean of the k nearest targets.
naiveBayes(list of list of any, list of any) ml.Model -- Fits a multiclass Gaussian naive Bayes classifier.
logisticRegression(list of list of any, list of any, ml.LogisticOptions?) ml.Model -- Fits a binary or one-vs-rest multiclass logistic regression by gradient descent with the options' learning rate and epochs.
logisticRegressionWith(list of list of any, list of any, ml.LogisticOptions) ml.Model -- Deprecated alias of ml.logisticRegression with the options (removed in 0.32.0).
kMeans(list of list of any, int, ml.KMeansOptions?) ml.Model -- Clusters the rows into k clusters by Lloyd's algorithm with k-means++ seeding from the math random source, within the options' iteration cap.
kMeansWith(list of list of any, int, ml.KMeansOptions) ml.Model -- Deprecated alias of ml.kMeans with the options (removed in 0.32.0).
pca(list of list of any, int) ml.Model -- Fits a principal component analysis keeping the given number of components.
decisionTree(list of list of any, list of any, ml.TreeOptions?) ml.Model -- Fits a CART classification tree with Gini impurity and the options' depth limit.
decisionTreeRegressor(list of list of any, list of any, ml.TreeOptions?) ml.Model -- Fits a CART regression tree with variance-reduction splits, mean-target leaves and the options' depth limit.
randomForest(list of list of any, list of any, ml.ForestOptions?) ml.Model -- Fits a random forest classifier of bagged Gini trees with random sqrt(features) split subsets, with the options' tree count and depth.
randomForestRegressor(list of list of any, list of any, ml.ForestOptions?) ml.Model -- Fits a random forest regressor that averages bagged regression trees, with the options' tree count and depth.
decisionTreeWith(list of list of any, list of any, ml.TreeOptions) ml.Model -- Deprecated alias of ml.decisionTree with the options (removed in 0.32.0).
decisionTreeRegressorWith(list of list of any, list of any, ml.TreeOptions) ml.Model -- Deprecated alias of ml.decisionTreeRegressor with the options (removed in 0.32.0).
randomForestWith(list of list of any, list of any, ml.ForestOptions) ml.Model -- Deprecated alias of ml.randomForest with the options (removed in 0.32.0).
randomForestRegressorWith(list of list of any, list of any, ml.ForestOptions) ml.Model -- Deprecated alias of ml.randomForestRegressor with the options (removed in 0.32.0).
standardScaler(list of list of any) ml.Model -- Fits a per-feature z-score scaler (mean and standard deviation) for ml.transform.
minMaxScaler(list of list of any) ml.Model -- Fits a per-feature scaler to [0, 1] for ml.transform.
predict(ml.Model, list of list of any) list of int|list of float -- Returns the predicted label, cluster or value for each row.
transform(ml.Model, list of list of any) list of list of float -- Returns the rows transformed by a fitted scaler or PCA model.
predictProba(ml.Model, list of list of any) list of float -- Returns the positive-class probability for each row from a binary logistic regression.
coefficients(ml.Model) list of float|list of list of float -- Returns a linear or logistic model's per-feature coefficients, one list per class for multiclass logistic.
intercept(ml.Model) float|list of float -- Returns a linear or logistic model's intercept, one per class for multiclass logistic.
centroids(ml.Model) list of list of float -- Returns the cluster centres of a k-means model.
components(ml.Model) list of list of float -- Returns the principal axes of a PCA model, one row per component.
explainedVariance(ml.Model) list of float -- Returns the variance ratio each PCA component captures.
featureImportances(ml.Model) list of float -- Returns a tree or forest model's Gini feature importances, summing to 1.
trainTestSplit(list of list of any, list of any, int|float) ml.Split -- Shuffles and splits rows and targets into train and test sets, with the test fraction in (0, 1).
kFold(int, int) list of ml.Fold -- Returns k contiguous folds of train and test index lists over the given sample count.
polynomialFeatures(list of list of any, int) list of list of float -- Expands each row to all monomials up to the degree, with a leading bias column.
accuracy(list of any, list of any) float -- Returns the fraction of predictions that exactly match the true labels.
precision(list of any, list of any, int|float?) float -- Returns TP / (TP + FP) for the positive label, 1 by default.
recall(list of any, list of any, int|float?) float -- Returns TP / (TP + FN) for the positive label, 1 by default.
f1(list of any, list of any, int|float?) float -- Returns the harmonic mean of precision and recall for the positive label, 1 by default.
confusionMatrix(list of any, list of any) ml.Confusion -- Returns the labels and a matrix of counts with rows as true and columns as predicted labels.
rocAuc(list of any, list of any) float -- Returns the tie-aware binary ROC AUC of 0/1 labels against predicted scores.
rmse(list of any, list of any) float -- Returns the root-mean-square error between true and predicted values.
mse(list of any, list of any) float -- Returns the mean squared error between true and predicted values.
mae(list of any, list of any) float -- Returns the mean absolute error between true and predicted values.
r2(list of any, list of any) float -- Returns the coefficient of determination R^2; throws for zero-variance targets.
logLoss(list of any, list of any) float -- Returns the binary cross-entropy of 0/1 labels against predicted probabilities.
`)
}
